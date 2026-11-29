package audio

import "math"

// Loudness returns the integrated loudness of mono pcm in LUFS (ITU-R
// BS.1770-4: K-weighting, 400 ms blocks with 75% overlap, an absolute gate
// at -70 LUFS and a relative gate 10 LU below the ungated level). It returns
// -Inf for silence or audio shorter than one block.
//
// Listen mode targets about -18 LUFS (AES TD1008 for speech streaming). It
// measures each voice once at calibration time and stores a fixed gain, so
// blocks are never normalised one by one (that causes audible pumping).
func Loudness(pcm []float32, rate int) float64 {
	k := append([]float32(nil), pcm...)
	kWeight(rate).Process(k)
	kHigh(rate).Process(k)
	block := int(0.4 * float64(rate))
	step := block / 4
	if len(k) < block {
		return math.Inf(-1)
	}
	var powers []float64
	for s := 0; s+block <= len(k); s += step {
		var sum float64
		for _, x := range k[s : s+block] {
			sum += float64(x) * float64(x)
		}
		powers = append(powers, sum/float64(block))
	}
	lufs := func(p float64) float64 { return -0.691 + 10*math.Log10(p) }
	gated := func(th float64) (float64, int) {
		var sum float64
		n := 0
		for _, p := range powers {
			if p > 0 && lufs(p) > th {
				sum += p
				n++
			}
		}
		if n == 0 {
			return 0, 0
		}
		return sum / float64(n), n
	}
	abs, n := gated(-70)
	if n == 0 {
		return math.Inf(-1)
	}
	rel, n := gated(lufs(abs) - 10)
	if n == 0 {
		return math.Inf(-1)
	}
	return lufs(rel)
}

// The two K-weighting stages, derived for any sample rate (the BS.1770
// tables give 48 kHz coefficients only; this is the bilinear form used by
// common open implementations).
func kWeight(rate int) *Biquad {
	// High-shelf "head" filter: +4 dB above ~1.68 kHz.
	const f0, g, q = 1681.974450955533, 3.999843853973347, 0.7071752369554196
	K := math.Tan(math.Pi * f0 / float64(rate))
	Vh := math.Pow(10, g/20)
	Vb := math.Pow(Vh, 0.4996667741545416)
	a0 := 1 + K/q + K*K
	return &Biquad{
		b0: (Vh + Vb*K/q + K*K) / a0,
		b1: 2 * (K*K - Vh) / a0,
		b2: (Vh - Vb*K/q + K*K) / a0,
		a1: 2 * (K*K - 1) / a0,
		a2: (1 - K/q + K*K) / a0,
	}
}

func kHigh(rate int) *Biquad {
	// RLB high-pass at ~38 Hz.
	const f0, q = 38.13547087602444, 0.5003270373238773
	K := math.Tan(math.Pi * f0 / float64(rate))
	a0 := 1 + K/q + K*K
	return &Biquad{b0: 1, b1: -2, b2: 1, a1: 2 * (K*K - 1) / a0, a2: (1 - K/q + K*K) / a0}
}

// GainTo returns the gain in dB that brings pcm to target LUFS.
func GainTo(pcm []float32, rate int, target float64) float64 {
	l := Loudness(pcm, rate)
	if math.IsInf(l, 0) || math.IsNaN(l) {
		return 0
	}
	return target - l
}
