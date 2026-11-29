// Package audio is listen mode's sound shop: it turns the separate clips a
// voice engine returns into continuous narration. Everything works on mono
// float32 PCM in [-1, 1] and is plain Go, so both platforms sound the same.
//
//   - trim each clip's own leading and trailing silence, so our pause ladder
//     decides the gaps;
//   - fade the joins (a few ms) so they never click;
//   - fill pauses with very quiet room tone instead of digital zero, which
//     avoids audible "gating" and keeps Bluetooth headsets from dozing off;
//   - apply a per-voice gain, so narrator, System and characters sit at the
//     same loudness, and an optional EQ preset for the System voice;
//   - limit peaks at the end.
package audio

import (
	"math"
	"math/rand"
)

// DB converts decibels to a linear gain.
func DB(db float64) float64 { return math.Pow(10, db/20) }

// Trim removes leading and trailing audio quieter than thresholdDB (dBFS),
// keeping guardMs on each side so word onsets and tails aren't clipped.
func Trim(pcm []float32, rate int, thresholdDB float64, guardMs int) []float32 {
	th := float32(DB(thresholdDB))
	a, b := 0, len(pcm)
	for a < b && abs32(pcm[a]) < th {
		a++
	}
	for b > a && abs32(pcm[b-1]) < th {
		b--
	}
	if a >= b {
		return nil
	}
	g := rate * guardMs / 1000
	return pcm[max(0, a-g):min(len(pcm), b+g)]
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// Fade applies an equal-power fade-in and fade-out of ms milliseconds, in place.
func Fade(pcm []float32, rate, inMs, outMs int) {
	n := len(pcm)
	fi := min(n/2, rate*inMs/1000)
	fo := min(n/2, rate*outMs/1000)
	for i := 0; i < fi; i++ {
		pcm[i] *= float32(math.Sin(0.5 * math.Pi * float64(i) / float64(fi)))
	}
	for i := 0; i < fo; i++ {
		pcm[n-1-i] *= float32(math.Sin(0.5 * math.Pi * float64(i) / float64(fo)))
	}
}

// Gain multiplies pcm by a gain in dB, in place.
func Gain(pcm []float32, db float64) {
	if db == 0 {
		return
	}
	g := float32(DB(db))
	for i := range pcm {
		pcm[i] *= g
	}
}

// RoomTone returns n samples of soft, low-passed noise at about levelDB dBFS
// RMS. A fixed seed keeps renders reproducible (so cached blocks don't change).
func RoomTone(n int, levelDB float64, seed int64) []float32 {
	out := make([]float32, n)
	if n == 0 {
		return out
	}
	r := rand.New(rand.NewSource(seed))
	// One-pole low-pass of white noise: warmer than hiss.
	var y float64
	const a = 0.08
	var sum float64
	for i := range out {
		y += a * (r.NormFloat64() - y)
		out[i] = float32(y)
		sum += y * y
	}
	rms := math.Sqrt(sum / float64(n))
	if rms == 0 {
		return out
	}
	g := float32(DB(levelDB) / rms)
	for i := range out {
		out[i] *= g
	}
	return out
}

// Limit is a simple look-ahead peak limiter: gain drops instantly to keep
// |x| under ceilingDB and recovers over releaseMs. In place.
func Limit(pcm []float32, rate int, ceilingDB float64, releaseMs int) {
	ceil := DB(ceilingDB)
	look := rate * 2 / 1000 // 2 ms look-ahead
	rel := math.Exp(-1 / (float64(rate) * float64(releaseMs) / 1000))
	gain := 1.0
	// Required gain at each sample = min over the look-ahead window.
	need := make([]float64, len(pcm))
	for i, x := range pcm {
		a := math.Abs(float64(x))
		need[i] = 1
		if a > ceil {
			need[i] = ceil / a
		}
	}
	// Sliding minimum over [i, i+look].
	win := make([]float64, len(pcm))
	for i := range pcm {
		m := need[i]
		for j := i + 1; j <= i+look && j < len(pcm); j++ {
			if need[j] < m {
				m = need[j]
			}
		}
		win[i] = m
	}
	for i := range pcm {
		if win[i] < gain {
			gain = win[i]
		} else {
			gain = win[i] + (gain-win[i])*rel
		}
		pcm[i] = float32(float64(pcm[i]) * gain)
	}
}

// Peak returns the highest absolute sample value in dBFS.
func Peak(pcm []float32) float64 {
	var p float32
	for _, x := range pcm {
		if a := abs32(x); a > p {
			p = a
		}
	}
	if p == 0 {
		return math.Inf(-1)
	}
	return 20 * math.Log10(float64(p))
}
