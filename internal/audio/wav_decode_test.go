package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// A WAV as Android's text-to-speech writes it: a LIST chunk before the
// data, 16 kHz, sometimes stereo.
func ttsWAV(rate, channels int, frames []int16, list bool) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	data := new(bytes.Buffer)
	for _, f := range frames {
		for c := 0; c < channels; c++ {
			_ = binary.Write(data, le, f)
		}
	}
	b.WriteString("RIFF")
	_ = binary.Write(&b, le, uint32(0)) // size left unset, as streamed files do
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	_ = binary.Write(&b, le, uint32(16))
	_ = binary.Write(&b, le, uint16(1))
	_ = binary.Write(&b, le, uint16(channels))
	_ = binary.Write(&b, le, uint32(rate))
	_ = binary.Write(&b, le, uint32(rate*2*channels))
	_ = binary.Write(&b, le, uint16(2*channels))
	_ = binary.Write(&b, le, uint16(16))
	if list {
		b.WriteString("LIST")
		_ = binary.Write(&b, le, uint32(5))
		b.WriteString("INFOx\x00") // odd size: padded to a word
	}
	b.WriteString("data")
	_ = binary.Write(&b, le, uint32(data.Len()))
	b.Write(data.Bytes())
	return b.Bytes()
}

func TestDecodeWAVChunksAndStereo(t *testing.T) {
	frames := []int16{0, 16384, -16384, 32767}
	for _, ch := range []int{1, 2} {
		pcm, rate, err := DecodeWAV(ttsWAV(16000, ch, frames, true))
		if err != nil || rate != 16000 || len(pcm) != len(frames) {
			t.Fatalf("channels %d: %d samples at %d, %v", ch, len(pcm), rate, err)
		}
		if math.Abs(float64(pcm[1])-0.5) > 0.001 || math.Abs(float64(pcm[2])+0.5) > 0.001 {
			t.Errorf("channels %d: samples %v", ch, pcm)
		}
	}
	if _, _, err := DecodeWAV([]byte("RIFF....WAVEjunk")); err == nil {
		t.Error("accepted a WAV with no format")
	}
}

func TestResample(t *testing.T) {
	// One second of a 440 Hz tone at 16 kHz becomes one second at 24 kHz,
	// still at 440 Hz (counted by zero crossings).
	in := make([]float32, 16000)
	for i := range in {
		in[i] = float32(math.Sin(2 * math.Pi * 440 * float64(i) / 16000))
	}
	out := Resample(in, 16000, 24000)
	if len(out) != 24000 {
		t.Fatalf("len = %d", len(out))
	}
	cross := 0
	for i := 1; i < len(out); i++ {
		if (out[i-1] < 0) != (out[i] < 0) {
			cross++
		}
	}
	if cross < 870 || cross > 890 {
		t.Errorf("zero crossings = %d, want about 880", cross)
	}
	if got := Resample(in, 16000, 16000); len(got) != len(in) {
		t.Error("same rate must be a no-op")
	}
}
