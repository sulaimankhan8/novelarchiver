package audio

import (
	"math"
	"path/filepath"
	"testing"
)

const rate = 24000

func sine(freq, ampDB, secs float64) []float32 {
	n := int(secs * rate)
	a := DB(ampDB)
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(a * math.Sin(2*math.Pi*freq*float64(i)/rate))
	}
	return out
}

func TestLoudness(t *testing.T) {
	// A 997 Hz sine with peak -20 dBFS has mean square 0.005: -23.01 dB,
	// minus 0.691 and plus K-weighting's ~+0.67 dB at 1 kHz ≈ -23.0 LUFS.
	got := Loudness(sine(997, -20, 5), rate)
	if math.Abs(got-(-23.0)) > 0.3 {
		t.Errorf("Loudness(997 Hz @ -20 dBFS) = %.2f LUFS, want about -23.0", got)
	}
	// 6 dB quieter is 6 LU quieter.
	if d := got - Loudness(sine(997, -26, 5), rate); math.Abs(d-6) > 0.05 {
		t.Errorf("6 dB step measured as %.2f LU", d)
	}
	// Silence (below the absolute gate) is -Inf, and gating ignores it:
	// sine + equal-length silence measures like the sine alone.
	mixed := append(sine(997, -20, 5), make([]float32, 5*rate)...)
	if d := Loudness(mixed, rate) - got; math.Abs(d) > 0.2 {
		t.Errorf("gating: silence moved loudness by %.2f LU", d)
	}
	if g := GainTo(sine(997, -20, 5), rate, -18); math.Abs(g-5) > 0.3 {
		t.Errorf("GainTo(-18) = %.2f dB, want about +5", g)
	}
}

func TestTrimFadeLimit(t *testing.T) {
	pcm := append(append(make([]float32, rate), sine(440, -6, 1)...), make([]float32, rate)...)
	tr := Trim(pcm, rate, -50, 15)
	if want := rate + 2*rate*15/1000; math.Abs(float64(len(tr)-want)) > 20 {
		t.Errorf("Trim kept %d samples, want about %d", len(tr), want)
	}
	f := append([]float32(nil), tr...)
	Fade(f, rate, 10, 10)
	if f[0] != 0 || math.Abs(float64(f[len(f)-1])) > 1e-6 {
		t.Error("fades must start and end at zero")
	}
	loud := sine(440, 3, 1) // clips above 0 dBFS
	Limit(loud, rate, -1, 80)
	if p := Peak(loud); p > -0.99 {
		t.Errorf("limiter let peaks through: %.2f dBFS", p)
	}
}

func TestFilters(t *testing.T) {
	rms := func(p []float32) float64 {
		var s float64
		for _, x := range p[len(p)/2:] {
			s += float64(x) * float64(x)
		}
		return math.Sqrt(s / float64(len(p)/2))
	}
	low := sine(80, -6, 1)
	HighPass(rate, 200).Process(low)
	if r := 20 * math.Log10(rms(low)/DB(-9)); r > -12 {
		t.Errorf("200 Hz high-pass left 80 Hz at %.1f dB", r)
	}
	mid := sine(1000, -6, 1)
	before := rms(mid)
	Apply(mid, rate, PresetSpeaker)
	if d := 20 * math.Log10(rms(mid)/before); math.Abs(d) > 3 {
		t.Errorf("speaker preset changed 1 kHz by %.1f dB", d)
	}
}

func TestMix(t *testing.T) {
	speech := func() []float32 {
		return append(append(make([]float32, rate/10), sine(300, -12, 0.5)...), make([]float32, rate/10)...)
	}
	m := Mix([]Part{{PCM: speech(), PauseMs: 500}, {PCM: speech(), PauseMs: 1000, Preset: PresetSpeaker}},
		MixOptions{Rate: rate, Seed: 7})
	if len(m.Starts) != 2 || m.Starts[0] != 0 {
		t.Fatalf("starts = %v", m.Starts)
	}
	gap := float64(m.Starts[1]-m.Ends[0]) / rate
	if math.Abs(gap-0.5) > 0.01 {
		t.Errorf("pause = %.3fs, want 0.5", gap)
	}
	// Pauses are room tone, not digital silence, but very quiet.
	pause := m.PCM[m.Ends[0]:m.Starts[1]]
	nonZero := 0
	for _, x := range pause {
		if x != 0 {
			nonZero++
		}
	}
	if nonZero < len(pause)/2 || Peak(pause) > -45 {
		t.Errorf("room tone: %d/%d non-zero, peak %.1f dBFS", nonZero, len(pause), Peak(pause))
	}
	// Same seed, same block (cached blocks stay stable).
	m2 := Mix([]Part{{PCM: speech(), PauseMs: 500}, {PCM: speech(), PauseMs: 1000, Preset: PresetSpeaker}},
		MixOptions{Rate: rate, Seed: 7})
	for i := range m.PCM {
		if m.PCM[i] != m2.PCM[i] {
			t.Fatal("mix is not deterministic")
		}
	}
}

func TestWAVRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := sine(440, -6, 0.2)
	p := filepath.Join(dir, "a.wav")
	if err := WriteWAV(p, in, rate); err != nil {
		t.Fatal(err)
	}
	out, r, err := ReadWAV(p)
	if err != nil || r != rate || len(out) != len(in) {
		t.Fatalf("ReadWAV: %v rate=%d len=%d", err, r, len(out))
	}
	for i := range in {
		if math.Abs(float64(in[i]-out[i])) > 1.0/16000 {
			t.Fatalf("sample %d: %v vs %v", i, in[i], out[i])
		}
	}
	raw := filepath.Join(dir, "a.f32")
	if err := WriteRaw(raw, in); err != nil {
		t.Fatal(err)
	}
	back, err := ReadRaw(raw)
	if err != nil || len(back) != len(in) || back[100] != in[100] {
		t.Fatal("raw round trip failed")
	}
	r16 := filepath.Join(dir, "a.pcm")
	if err := WriteRaw16(r16, in); err != nil {
		t.Fatal(err)
	}
	b16, err := ReadRaw16(r16)
	if err != nil || len(b16) != len(in) || math.Abs(float64(b16[100]-in[100])) > 1.0/16000 {
		t.Fatal("16-bit raw round trip failed")
	}
}
