package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
)

// WriteWAV writes mono 16-bit PCM WAV (what <audio> and ExoPlayer both play
// with no decoder). The file is written beside path and renamed, so a
// player never sees half a block.
func WriteWAV(path string, pcm []float32, rate int) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<16)
	if err := EncodeWAV(w, pcm, rate); err != nil {
		f.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// EncodeWAV writes a WAV stream.
func EncodeWAV(w io.Writer, pcm []float32, rate int) error {
	n := uint32(len(pcm) * 2)
	le := binary.LittleEndian
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	le.PutUint32(hdr[4:], 36+n)
	copy(hdr[8:], "WAVEfmt ")
	le.PutUint32(hdr[16:], 16)
	le.PutUint16(hdr[20:], 1) // PCM
	le.PutUint16(hdr[22:], 1) // mono
	le.PutUint32(hdr[24:], uint32(rate))
	le.PutUint32(hdr[28:], uint32(rate*2))
	le.PutUint16(hdr[32:], 2)
	le.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	le.PutUint32(hdr[40:], n)
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	buf := make([]byte, 2*4096)
	for i := 0; i < len(pcm); i += 4096 {
		chunk := pcm[i:min(len(pcm), i+4096)]
		for j, x := range chunk {
			v := math.Max(-1, math.Min(1, float64(x)))
			le.PutUint16(buf[2*j:], uint16(int16(math.Round(v*32767))))
		}
		if _, err := w.Write(buf[:2*len(chunk)]); err != nil {
			return err
		}
	}
	return nil
}

// ReadWAV reads a mono 16-bit PCM WAV written by WriteWAV.
func ReadWAV(path string) ([]float32, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	return DecodeWAV(data)
}

// DecodeWAV reads 16-bit PCM WAV (mono, or stereo mixed down), walking the
// chunks: Android's text-to-speech and other writers add LIST and other
// chunks before "data".
func DecodeWAV(data []byte) ([]float32, int, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, errors.New("not a WAV file")
	}
	le := binary.LittleEndian
	var rate, channels, bits int
	var body []byte
	for off := 12; off+8 <= len(data); {
		id := string(data[off : off+4])
		raw := le.Uint32(data[off+4:])
		start := off + 8
		end := len(data)
		if uint64(raw) <= uint64(len(data)-start) {
			end = start + int(raw)
		}
		if end > len(data) {
			end = len(data) // a streamed file may leave the size at 0 or too big
		}
		switch id {
		case "fmt ":
			if end-start < 16 {
				return nil, 0, errors.New("bad WAV format chunk")
			}
			if le.Uint16(data[start:]) != 1 {
				return nil, 0, errors.New("only PCM WAV is supported")
			}
			channels = int(le.Uint16(data[start+2:]))
			rate = int(le.Uint32(data[start+4:]))
			bits = int(le.Uint16(data[start+14:]))
		case "data":
			if raw == 0 || raw == 0xFFFFFFFF {
				end = len(data)
			}
			body = data[start:end]
		}
		off = end + end%2 // chunks are word aligned
		if body != nil {
			break
		}
	}
	if rate == 0 || bits != 16 || channels < 1 || channels > 2 || body == nil {
		return nil, 0, errors.New("only 16-bit mono or stereo PCM WAV is supported")
	}
	n := len(body) / (2 * channels)
	pcm := make([]float32, n)
	for i := 0; i < n; i++ {
		var v float32
		for c := 0; c < channels; c++ {
			v += float32(int16(le.Uint16(body[2*(i*channels+c):])))
		}
		pcm[i] = v / float32(channels) / 32767
	}
	return pcm, rate, nil
}

// Resample converts PCM from one sample rate to another (linear
// interpolation, with a light low-pass first when going down): good enough
// for speech from a system voice at 16 or 22.05 kHz.
func Resample(pcm []float32, from, to int) []float32 {
	if from == to || from <= 0 || to <= 0 || len(pcm) == 0 {
		return pcm
	}
	src := pcm
	if to < from {
		src = append([]float32(nil), pcm...)
		LowPass(from, float64(to)*0.45).Process(src)
	}
	n := int(int64(len(src)) * int64(to) / int64(from))
	out := make([]float32, n)
	step := float64(from) / float64(to)
	for i := range out {
		x := float64(i) * step
		j := int(x)
		f := float32(x - float64(j))
		if j+1 < len(src) {
			out[i] = src[j]*(1-f) + src[j+1]*f
		} else {
			out[i] = src[len(src)-1]
		}
	}
	return out
}

// WriteRaw stores float32 PCM as raw little-endian samples (clip cache).
func WriteRaw(path string, pcm []float32) error {
	buf := make([]byte, 4*len(pcm))
	for i, x := range pcm {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadRaw loads float32 PCM written by WriteRaw.
func ReadRaw(path string) ([]float32, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pcm := make([]float32, len(buf)/4)
	for i := range pcm {
		pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
	}
	return pcm, nil
}

// WriteRaw16 stores PCM as raw little-endian 16-bit samples: half the size
// of float32, and the same resolution the blocks are written at.
func WriteRaw16(path string, pcm []float32) error {
	buf := make([]byte, 2*len(pcm))
	for i, x := range pcm {
		v := math.Max(-1, math.Min(1, float64(x)))
		binary.LittleEndian.PutUint16(buf[2*i:], uint16(int16(math.Round(v*32767))))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadRaw16 loads PCM written by WriteRaw16.
func ReadRaw16(path string) ([]float32, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pcm := make([]float32, len(buf)/2)
	for i := range pcm {
		pcm[i] = float32(int16(binary.LittleEndian.Uint16(buf[2*i:]))) / 32767
	}
	return pcm, nil
}
