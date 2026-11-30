package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
)

func TestFLACRoundTrip(t *testing.T) {
	rate := 24000
	// Speech-like: tones with an envelope, noise, silences, and a last
	// partial block.
	n := rate*3 + 1234
	pcm := make([]float32, n)
	rng := rand.New(rand.NewSource(1))
	for i := range pcm {
		tt := float64(i) / float64(rate)
		env := math.Max(0, math.Sin(2*math.Pi*1.3*tt))
		pcm[i] = float32(env * (0.3*math.Sin(2*math.Pi*180*tt) + 0.15*math.Sin(2*math.Pi*720*tt) + 0.02*rng.NormFloat64()))
	}
	for i := rate; i < rate+5000; i++ {
		pcm[i] = 0 // silence: constant subframes
	}
	var buf bytes.Buffer
	if err := EncodeFLAC(&buf, pcm, rate); err != nil {
		t.Fatal(err)
	}
	got, gotRate, err := decodeFLACInt(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if gotRate != rate || len(got) != n {
		t.Fatalf("rate %d, %d samples", gotRate, len(got))
	}
	for i, v := range pcm {
		want := int32(v * 32767)
		if got[i] != want {
			t.Fatalf("sample %d = %d, want %d", i, got[i], want)
		}
	}
	ratio := float64(buf.Len()) / float64(44+2*n)
	t.Logf("FLAC is %.0f%% of WAV", ratio*100)
	if ratio > 0.8 {
		t.Errorf("hardly compressed: %.2f", ratio)
	}
}

func TestFLACSeekTable(t *testing.T) {
	for _, n := range []int{0, 1000, flacBlock, flacBlock*5 + 77} {
		pcm := make([]float32, n)
		for i := range pcm {
			pcm[i] = float32(0.4 * math.Sin(float64(i*i)/90000))
		}
		var buf bytes.Buffer
		if err := EncodeFLAC(&buf, pcm, 24000); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		if got := binary.BigEndian.Uint32(data[8:]); got != flacBlock<<16|flacBlock {
			t.Errorf("%d samples: block sizes %08x, want both %d", n, got, flacBlock)
		}
		if data[42] != 0x83 {
			t.Fatalf("%d samples: no SEEKTABLE after STREAMINFO", n)
		}
		size := int(data[43])<<16 | int(data[44])<<8 | int(data[45])
		points := (n + flacBlock - 1) / flacBlock
		if size != 18*points {
			t.Fatalf("%d samples: SEEKTABLE of %d bytes, want %d points", n, size, points)
		}
		audio := data[46+size:]
		for k := 0; k < points; k++ {
			p := data[46+18*k:]
			at, off, count := binary.BigEndian.Uint64(p), binary.BigEndian.Uint64(p[8:]), binary.BigEndian.Uint16(p[16:])
			if at != uint64(k*flacBlock) || int(count) != min(flacBlock, n-k*flacBlock) {
				t.Errorf("point %d: sample %d, %d samples", k, at, count)
			}
			// The frame it points at: the sync code, then its own number.
			if f := audio[off:]; f[0] != 0xFF || f[1] != 0xF8 || f[4] != byte(k) {
				t.Errorf("point %d is not at frame %d: % x", k, k, f[:5])
			}
		}
		got, _, err := decodeFLACInt(data)
		if err != nil || len(got) != n {
			t.Fatalf("decode: %d samples, %v", len(got), err)
		}
	}
}

// oldFLAC writes a file as it was before every frame said its sample rate:
// "from STREAMINFO" (code 0), and no seek table.
func oldFLAC(t *testing.T, s []int32, rate int) []byte {
	t.Helper()
	b := encodeFLACInt(s, rate)
	out := append([]byte{0x66, 0x4C, 0x61, 0x43, 0x80}, b[5:42]...) // "fLaC", STREAMINFO (last)
	copy(out[12:18], make([]byte, 6))                               // frame sizes unknown
	for k, at := 0, 0; at < len(s); k, at = k+1, at+flacBlock {
		var buf bytes.Buffer
		writeFrame(&buf, s[at:min(at+flacBlock, len(s))], k, rate)
		f := buf.Bytes()
		f[2] &= 0xF0
		num := &bitWriter{}
		writeUTF8(num, uint64(k))
		h := 4 + len(num.bytes())
		if f[2] == 0x70 {
			h += 2
		}
		f[h] = crc8(f[:h])
		sum := crc16(f[:len(f)-2])
		f[len(f)-2], f[len(f)-1] = byte(sum>>8), byte(sum)
		out = append(out, f...)
	}
	return out
}

func TestRepairFLAC(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, rate := range []int{16000, 22050, 24000} {
		for _, n := range []int{1, 700, flacBlock, flacBlock*3 + 1, flacBlock*150 + 900} { // 150: two-byte frame numbers
			s := make([]int32, n)
			for i := range s {
				s[i] = int32(6000*math.Sin(float64(i)/40)*math.Sin(float64(i)/9000)) + int32(rng.Intn(60))
			}
			old := oldFLAC(t, s, rate)
			if was, _, err := decodeFLACInt(old); err != nil || len(was) != n {
				t.Fatalf("%d Hz, %d samples: the older file doesn't decode: %v", rate, n, err)
			}
			got, err := RepairFLAC(old)
			if err != nil {
				t.Fatalf("%d Hz, %d samples: %v", rate, n, err)
			}
			if want := encodeFLACInt(s, rate); !bytes.Equal(got, want) {
				t.Errorf("%d Hz, %d samples: repaired file differs from a new one", rate, n)
			}
			if again, err := RepairFLAC(got); err != nil || !bytes.Equal(again, got) {
				t.Errorf("repairing twice changed the file: %v", err)
			}
			if n > flacBlock {
				old[len(old)/2] ^= 0x10
				if _, err := RepairFLAC(old); err == nil {
					t.Error("a damaged file was accepted")
				}
			}
		}
	}
	// A rate with no short code is written out in each frame.
	s := make([]int32, 5000)
	for i := range s {
		s[i] = int32(i % 900)
	}
	got, rate, err := decodeFLACInt(encodeFLACInt(s, 11025))
	if err != nil || rate != 11025 || len(got) != len(s) || got[4500] != s[4500] {
		t.Errorf("11025 Hz: %d Hz, %d samples, %v", rate, len(got), err)
	}
}
