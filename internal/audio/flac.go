package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
)

// A small FLAC encoder for listen mode's cached blocks: mono, 16-bit,
// fixed blocks of 4096 samples, each subframe the best of FLAC's fixed
// predictors (orders 0-4) with partitioned Rice coding. Lossless, about
// half the size of WAV for speech, and played by WebView2, Android's
// WebView and ExoPlayer alike. No dependencies, no cgo.

const flacBlock = 4096

// EncodeFLAC writes PCM (-1..1) as a FLAC stream.
func EncodeFLAC(w io.Writer, pcm []float32, rate int) error {
	s := make([]int32, len(pcm))
	for i, v := range pcm {
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		s[i] = int32(v * 32767)
	}
	_, err := w.Write(encodeFLACInt(s, rate))
	return err
}

func encodeFLACInt(s []int32, rate int) []byte {
	var f flacFile
	for frame, at := 0, 0; at < len(s); frame, at = frame+1, at+flacBlock {
		end := at + flacBlock
		if end > len(s) {
			end = len(s)
		}
		var buf bytes.Buffer
		writeFrame(&buf, s[at:end], frame, rate)
		f.add(buf.Bytes(), end-at)
	}
	return f.bytes(rate)
}

// flacFile collects a stream's frames, then puts its headers in front.
type flacFile struct {
	frames             []byte
	seek               []byte // SEEKTABLE: 18 bytes a frame
	total              int    // samples
	minFrame, maxFrame int    // bytes
}

func (f *flacFile) add(frame []byte, samples int) {
	if f.minFrame == 0 || len(frame) < f.minFrame {
		f.minFrame = len(frame)
	}
	if len(frame) > f.maxFrame {
		f.maxFrame = len(frame)
	}
	f.seek = binary.BigEndian.AppendUint64(f.seek, uint64(f.total))
	f.seek = binary.BigEndian.AppendUint64(f.seek, uint64(len(f.frames)))
	f.seek = binary.BigEndian.AppendUint16(f.seek, uint16(samples))
	f.frames = append(f.frames, frame...)
	f.total += samples
}

// bytes is the whole file: STREAMINFO, then a SEEKTABLE with every frame
// (0.17 s at 24 kHz, about 0.5% of the file), so a player jumps straight
// to the right one instead of searching the file for it.
func (f *flacFile) bytes(rate int) []byte {
	out := append([]byte("fLaC"), 0x00, 0, 0, 34)
	var si [34]byte
	// The block sizes leave out the last, shorter block.
	binary.BigEndian.PutUint16(si[0:], flacBlock)
	binary.BigEndian.PutUint16(si[2:], flacBlock)
	putUint24(si[4:], f.minFrame)
	putUint24(si[7:], f.maxFrame)
	// 20 bits rate, 3 bits channels-1, 5 bits bps-1, 36 bits total samples.
	v := uint64(rate)<<44 | uint64(0)<<41 | uint64(15)<<36 | (uint64(f.total) & (1<<36 - 1))
	binary.BigEndian.PutUint64(si[10:], v)
	// MD5 left zero: "not computed", which decoders accept.
	out = append(out, si[:]...)
	out = append(out, 0x83, 0, 0, 0) // SEEKTABLE, the last metadata block
	putUint24(out[len(out)-3:], len(f.seek))
	out = append(out, f.seek...)
	return append(out, f.frames...)
}

// RepairFLAC rewrites a file made before every frame said its sample rate
// (see writeFrame), which Android can't seek in. The sound isn't touched
// or decoded: only the frame headers and checksums change, and the seek
// table is added. A file that needs nothing comes back as it is.
func RepairFLAC(data []byte) ([]byte, error) {
	start, rate, total, err := flacHead(data)
	if err != nil {
		return nil, err
	}
	if start == len(data) || start+4 > len(data) || data[start+2]&0x0F != 0 {
		return data, nil
	}
	code, known := flacRates[rate]
	if !known { // no short code to write in place: make it again
		s, _, err := decodeFLACInt(data)
		if err != nil {
			return nil, err
		}
		return encodeFLACInt(s, rate), nil
	}
	var f flacFile
	for frame, pos := 0, start; pos < len(data); frame++ {
		hdr := frameHeaderLen(data[pos:], frame)
		if hdr == 0 {
			return nil, errors.New("flac: frame header")
		}
		n := min(flacBlock, total-f.total)
		// The frame ends where its checksum matches and the next one starts
		// (or the file ends).
		end := -1
		crc := crc16(data[pos : pos+hdr])
		for i := pos + hdr; i+2 <= len(data); i++ {
			if (i+2 == len(data) || frameHeaderLen(data[i+2:], frame+1) > 0) && binary.BigEndian.Uint16(data[i:]) == crc {
				end = i
				break
			}
			crc = crc16Next(crc, data[i])
		}
		if end < 0 || n <= 0 {
			return nil, errors.New("flac: frame end")
		}
		out := append([]byte(nil), data[pos:end]...)
		out[2] |= byte(code)
		out[hdr-1] = crc8(out[:hdr-1])
		sum := crc16(out)
		f.add(append(out, byte(sum>>8), byte(sum)), n)
		pos = end + 2
	}
	if f.total != total {
		return nil, errors.New("flac: total samples")
	}
	return f.bytes(rate), nil
}

// frameHeaderLen is the length of the header at the start of b if it's
// frame number n of an older file (no sample rate of its own), or 0.
func frameHeaderLen(b []byte, n int) int {
	if len(b) < 6 || b[0] != 0xFF || b[1] != 0xF8 || b[2] != 0xC0 && b[2] != 0x70 || b[3] != 0x08 {
		return 0
	}
	num := &bitWriter{}
	writeUTF8(num, uint64(n))
	want := num.bytes()
	l := 4 + len(want)
	if b[2] == 0x70 {
		l += 2 // the block size
	}
	if len(b) <= l || !bytes.Equal(b[4:4+len(want)], want) || crc8(b[:l]) != b[l] {
		return 0
	}
	return l + 1
}

// flacHead reads the metadata: where the frames start, and STREAMINFO's
// sample rate and length.
func flacHead(data []byte) (start, rate, total int, err error) {
	if len(data) < 42 {
		return 0, 0, 0, errors.New("flac: too short")
	}
	if string(data[:4]) != "fLaC" || data[4]&0x7F != 0 {
		return 0, 0, 0, errors.New("flac: not one of ours")
	}
	v := binary.BigEndian.Uint64(data[18:])
	// Files from before the SEEKTABLE have nothing after STREAMINFO.
	start = 4
	for last := false; !last; {
		if start+4 > len(data) {
			return 0, 0, 0, errors.New("flac: cut short")
		}
		last = data[start]&0x80 != 0
		start += 4 + (int(data[start+1])<<16 | int(data[start+2])<<8 | int(data[start+3]))
	}
	if start > len(data) {
		return 0, 0, 0, errors.New("flac: cut short")
	}
	return start, int(v >> 44), int(v & (1<<36 - 1)), nil
}

func putUint24(b []byte, v int) { b[0], b[1], b[2] = byte(v>>16), byte(v>>8), byte(v) }

// WriteFLAC writes PCM to a FLAC file.
func WriteFLAC(path string, pcm []float32, rate int) error {
	var buf bytes.Buffer
	if err := EncodeFLAC(&buf, pcm, rate); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// flacRates are the sample rates a frame header has a code for.
var flacRates = map[int]uint64{8000: 4, 16000: 5, 22050: 6, 24000: 7, 32000: 8, 44100: 9, 48000: 10, 96000: 11}

// rateInHz is the code for a rate written out after the frame number.
const rateInHz = 13

func writeFrame(out *bytes.Buffer, s []int32, frame, rate int) {
	bw := &bitWriter{}
	// Header: sync (14 bits) + reserved 0 + fixed blocking (0).
	bw.bits(0x3FFE, 14)
	bw.bits(0, 1)
	bw.bits(0, 1)
	n := len(s)
	if n == flacBlock {
		bw.bits(0xC, 4) // 256 * 2^(12-8) = 4096
	} else {
		bw.bits(0x7, 4) // 16-bit (blocksize-1) follows the frame number
	}
	// Every frame says its sample rate. "From STREAMINFO" (0) is allowed,
	// but Android's decoder forgets STREAMINFO when a seek flushes it, and
	// then gives no sound for the rest of the file.
	code, known := flacRates[rate]
	if !known {
		code = rateInHz
	}
	bw.bits(code, 4)
	bw.bits(0, 4)   // mono
	bw.bits(0x4, 3) // 16 bits per sample
	bw.bits(0, 1)   // reserved
	writeUTF8(bw, uint64(frame))
	if n != flacBlock {
		bw.bits(uint64(n-1), 16)
	}
	if !known {
		bw.bits(uint64(rate), 16)
	}
	hdr := bw.bytes()
	bw.byte8(crc8(hdr))
	writeSubframe(bw, s)
	bw.align()
	body := bw.bytes()
	crc := crc16(body)
	out.Write(body)
	out.Write([]byte{byte(crc >> 8), byte(crc)})
}

// writeUTF8 is FLAC's UTF-8-like frame number coding.
func writeUTF8(bw *bitWriter, v uint64) {
	switch {
	case v < 0x80:
		bw.bits(v, 8)
	case v < 0x800:
		bw.bits(0xC0|(v>>6), 8)
		bw.bits(0x80|(v&0x3F), 8)
	case v < 0x10000:
		bw.bits(0xE0|(v>>12), 8)
		bw.bits(0x80|((v>>6)&0x3F), 8)
		bw.bits(0x80|(v&0x3F), 8)
	default:
		bw.bits(0xF0|(v>>18), 8)
		bw.bits(0x80|((v>>12)&0x3F), 8)
		bw.bits(0x80|((v>>6)&0x3F), 8)
		bw.bits(0x80|(v&0x3F), 8)
	}
}

// residuals for a fixed predictor of the given order.
func fixedResidual(s []int32, order int) []int32 {
	r := make([]int32, len(s)-order)
	for i := order; i < len(s); i++ {
		var p int32
		switch order {
		case 1:
			p = s[i-1]
		case 2:
			p = 2*s[i-1] - s[i-2]
		case 3:
			p = 3*s[i-1] - 3*s[i-2] + s[i-3]
		case 4:
			p = 4*s[i-1] - 6*s[i-2] + 4*s[i-3] - s[i-4]
		}
		r[i-order] = s[i] - p
	}
	return r
}

func zigzag(v int32) uint32 { return uint32((v << 1) ^ (v >> 31)) }

// riceCost is the bits to code res with parameter k.
func riceCost(res []int32, k uint) int {
	bits := 0
	for _, v := range res {
		bits += int(zigzag(v)>>k) + 1 + int(k)
	}
	return bits
}

func bestRice(res []int32) (uint, int) {
	var sum uint64
	for _, v := range res {
		sum += uint64(zigzag(v))
	}
	// Start near the optimum (log2 of the mean) and check its neighbours.
	k0 := uint(0)
	if len(res) > 0 {
		for mean := sum / uint64(len(res)); mean > 1 && k0 < 14; mean >>= 1 {
			k0++
		}
	}
	best, bestK := -1, uint(0)
	for k := k0; k <= k0+1 && k <= 14; k++ {
		if c := riceCost(res, k); best < 0 || c < best {
			best, bestK = c, k
		}
	}
	if k0 > 0 {
		if c := riceCost(res, k0-1); c < best {
			best, bestK = c, k0-1
		}
	}
	return bestK, best
}

func writeSubframe(bw *bitWriter, s []int32) {
	n := len(s)
	constant := true
	for _, v := range s[1:] {
		if v != s[0] {
			constant = false
			break
		}
	}
	if constant {
		bw.bits(0, 1)
		bw.bits(0, 6) // CONSTANT
		bw.bits(0, 1)
		bw.bits(uint64(uint16(int16(s[0]))), 16)
		return
	}
	// Pick the fixed order and partition order that code smallest.
	bestBits, bestOrder, bestPart := -1, 0, 0
	for order := 0; order <= 4 && order < n; order++ {
		res := fixedResidual(s, order)
		for part := 0; part <= 6; part++ {
			ps := n >> part
			if n%(1<<part) != 0 || ps <= order {
				break
			}
			bits := 6
			off := 0
			for p := 0; p < 1<<part; p++ {
				cnt := ps
				if p == 0 {
					cnt -= order
				}
				_, c := bestRice(res[off : off+cnt])
				bits += 4 + c
				off += cnt
			}
			bits += order * 16
			if bestBits < 0 || bits < bestBits {
				bestBits, bestOrder, bestPart = bits, order, part
			}
		}
	}
	if bestBits < 0 || bestBits >= n*16 {
		bw.bits(0, 1)
		bw.bits(1, 6) // VERBATIM
		bw.bits(0, 1)
		for _, v := range s {
			bw.bits(uint64(uint16(int16(v))), 16)
		}
		return
	}
	bw.bits(0, 1)
	bw.bits(uint64(0x08|bestOrder), 6) // FIXED, order
	bw.bits(0, 1)
	for i := 0; i < bestOrder; i++ {
		bw.bits(uint64(uint16(int16(s[i]))), 16)
	}
	res := fixedResidual(s, bestOrder)
	bw.bits(0, 2) // Rice, 4-bit parameters
	bw.bits(uint64(bestPart), 4)
	ps := n >> bestPart
	off := 0
	for p := 0; p < 1<<bestPart; p++ {
		cnt := ps
		if p == 0 {
			cnt -= bestOrder
		}
		part := res[off : off+cnt]
		k, _ := bestRice(part)
		bw.bits(uint64(k), 4)
		for _, v := range part {
			u := zigzag(v)
			q := u >> k
			for ; q >= 32; q -= 32 {
				bw.bits(0, 32)
			}
			bw.bits(1, uint(q)+1) // q zeros, then a one
			if k > 0 {
				bw.bits(uint64(u&(1<<k-1)), k)
			}
		}
		off += cnt
	}
}

// bitWriter packs bits most-significant first.
type bitWriter struct {
	buf  []byte
	acc  uint64
	nacc uint
}

func (b *bitWriter) bits(v uint64, n uint) {
	for n > 0 {
		take := n
		if take > 32 {
			take = 32
		}
		n -= take
		b.acc = b.acc<<take | (v>>n)&(1<<take-1)
		b.nacc += take
		for b.nacc >= 8 {
			b.nacc -= 8
			b.buf = append(b.buf, byte(b.acc>>b.nacc))
		}
	}
}

func (b *bitWriter) byte8(v byte) { b.bits(uint64(v), 8) }

func (b *bitWriter) align() {
	if b.nacc > 0 {
		b.bits(0, 8-b.nacc)
	}
}

// bytes returns the whole bytes written so far.
func (b *bitWriter) bytes() []byte { return b.buf }

func crc8(data []byte) byte {
	var c byte
	for _, d := range data {
		c ^= d
		for i := 0; i < 8; i++ {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

func crc16(data []byte) uint16 {
	var c uint16
	for _, d := range data {
		c = crc16Next(c, d)
	}
	return c
}

func crc16Next(c uint16, d byte) uint16 {
	c ^= uint16(d) << 8
	for i := 0; i < 8; i++ {
		if c&0x8000 != 0 {
			c = c<<1 ^ 0x8005
		} else {
			c <<= 1
		}
	}
	return c
}

// decodeFLACInt reads back what EncodeFLAC writes (constant, verbatim and
// fixed subframes, Rice partitions), checking every CRC. It is not a
// general FLAC decoder.
type bitReader struct {
	b   []byte
	pos uint // bit position
}

func (r *bitReader) bits(n uint) uint64 {
	var v uint64
	for i := uint(0); i < n; i++ {
		byteI := r.pos / 8
		bit := (r.b[byteI] >> (7 - r.pos%8)) & 1
		v = v<<1 | uint64(bit)
		r.pos++
	}
	return v
}

func signed(v uint64, n uint) int32 { return int32(int64(v<<(64-n)) >> (64 - n)) }

func decodeFLACInt(data []byte) ([]int32, int, error) {
	pos, rate, total, err := flacHead(data)
	if err != nil {
		return nil, 0, err
	}
	var out []int32
	for pos < len(data) {
		start := pos
		r := &bitReader{b: data[pos:]}
		if r.bits(14) != 0x3FFE {
			return nil, 0, errors.New("sync")
		}
		r.bits(2)
		bs := r.bits(4)
		sr := r.bits(4)
		r.bits(4 + 3 + 1)
		first := r.bits(8)
		extra := 0
		for m := uint64(0x80); first&m != 0 && m > 0x08; m >>= 1 {
			extra++
		}
		if extra > 1 {
			r.bits(uint(8 * (extra - 1)))
		}
		n := flacBlock
		if bs == 0x7 {
			n = int(r.bits(16)) + 1
		}
		if sr == rateInHz {
			r.bits(16)
		}
		hdrLen := r.pos / 8
		if crc8(data[start:start+int(hdrLen)]) != byte(r.bits(8)) {
			return nil, 0, errors.New("crc8")
		}
		r.bits(1)
		typ := r.bits(6)
		r.bits(1)
		s := make([]int32, n)
		switch {
		case typ == 0:
			c := signed(r.bits(16), 16)
			for i := range s {
				s[i] = c
			}
		case typ == 1:
			for i := range s {
				s[i] = signed(r.bits(16), 16)
			}
		case typ&0x38 == 0x08:
			order := int(typ & 7)
			for i := 0; i < order; i++ {
				s[i] = signed(r.bits(16), 16)
			}
			r.bits(2)
			part := r.bits(4)
			ps := n >> part
			var res []int32
			for p := 0; p < 1<<part; p++ {
				k := uint(r.bits(4))
				cnt := ps
				if p == 0 {
					cnt -= order
				}
				for j := 0; j < cnt; j++ {
					q := uint32(0)
					for r.bits(1) == 0 {
						q++
					}
					u := q<<k | uint32(r.bits(k))
					res = append(res, int32(u>>1)^-int32(u&1))
				}
			}
			for i := order; i < n; i++ {
				var p int32
				switch order {
				case 1:
					p = s[i-1]
				case 2:
					p = 2*s[i-1] - s[i-2]
				case 3:
					p = 3*s[i-1] - 3*s[i-2] + s[i-3]
				case 4:
					p = 4*s[i-1] - 6*s[i-2] + 4*s[i-3] - s[i-4]
				}
				s[i] = res[i-order] + p
			}
		default:
			return nil, 0, errors.New("subframe type")
		}
		if r.pos%8 != 0 {
			r.bits(8 - r.pos%8)
		}
		end := start + int(r.pos/8)
		crc := binary.BigEndian.Uint16(data[end:])
		if crc16(data[start:end]) != crc {
			return nil, 0, errors.New("crc16")
		}
		pos = end + 2
		out = append(out, s...)
	}
	if len(out) != total {
		return nil, 0, errors.New("total samples")
	}
	return out, rate, nil
}

// DecodeFLAC reads a FLAC stream written by EncodeFLAC.
func DecodeFLAC(data []byte) ([]float32, int, error) {
	s, rate, err := decodeFLACInt(data)
	if err != nil {
		return nil, 0, err
	}
	pcm := make([]float32, len(s))
	for i, v := range s {
		pcm[i] = float32(v) / 32767
	}
	return pcm, rate, nil
}

// ReadAudio reads a block file: FLAC, or WAV from before FLAC.
func ReadAudio(path string) ([]float32, int, error) {
	if strings.HasSuffix(path, ".flac") {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, 0, err
		}
		return DecodeFLAC(data)
	}
	return ReadWAV(path)
}
