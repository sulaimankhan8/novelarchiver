package audio

import "math"

// Biquad is a second-order IIR filter (RBJ Audio EQ Cookbook).
type Biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

// HighPass returns a Butterworth-Q high-pass at fc Hz.
func HighPass(rate int, fc float64) *Biquad { return rbj(rate, fc, math.Sqrt2/2, "hp", 0) }

// LowPass returns a Butterworth-Q low-pass at fc Hz.
func LowPass(rate int, fc float64) *Biquad { return rbj(rate, fc, math.Sqrt2/2, "lp", 0) }

// Peaking returns a peaking EQ at fc Hz with gain db and quality q.
func Peaking(rate int, fc, q, db float64) *Biquad { return rbj(rate, fc, q, "peak", db) }

// HighShelf returns a high-shelf at fc Hz with gain db.
func HighShelf(rate int, fc, db float64) *Biquad { return rbj(rate, fc, math.Sqrt2/2, "hs", db) }

func rbj(rate int, fc, q float64, kind string, db float64) *Biquad {
	w := 2 * math.Pi * fc / float64(rate)
	cw, sw := math.Cos(w), math.Sin(w)
	alpha := sw / (2 * q)
	A := math.Pow(10, db/40)
	var b0, b1, b2, a0, a1, a2 float64
	switch kind {
	case "lp":
		b0, b1, b2 = (1-cw)/2, 1-cw, (1-cw)/2
		a0, a1, a2 = 1+alpha, -2*cw, 1-alpha
	case "hp":
		b0, b1, b2 = (1+cw)/2, -(1 + cw), (1+cw)/2
		a0, a1, a2 = 1+alpha, -2*cw, 1-alpha
	case "peak":
		b0, b1, b2 = 1+alpha*A, -2*cw, 1-alpha*A
		a0, a1, a2 = 1+alpha/A, -2*cw, 1-alpha/A
	case "hs":
		sq := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) + (A-1)*cw + sq)
		b1 = -2 * A * ((A - 1) + (A+1)*cw)
		b2 = A * ((A + 1) + (A-1)*cw - sq)
		a0 = (A + 1) - (A-1)*cw + sq
		a1 = 2 * ((A - 1) - (A+1)*cw)
		a2 = (A + 1) - (A-1)*cw - sq
	}
	return &Biquad{b0: b0 / a0, b1: b1 / a0, b2: b2 / a0, a1: a1 / a0, a2: a2 / a0}
}

// Process filters pcm in place, keeping state between calls.
func (f *Biquad) Process(pcm []float32) {
	for i, xf := range pcm {
		x := float64(xf)
		y := f.b0*x + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
		f.x2, f.x1 = f.x1, x
		f.y2, f.y1 = f.y1, y
		pcm[i] = float32(y)
	}
}

// Preset is a voice colouring applied before mixing.
type Preset string

const (
	PresetClean   Preset = ""        // no processing
	PresetSpeaker Preset = "speaker" // the System: band-limited, a touch of presence
	PresetRoom    Preset = "room"    // speaker plus a short small-room reverb
)

// Apply colours a clip with a preset, in place (same length).
func Apply(pcm []float32, rate int, p Preset) {
	switch p {
	case PresetSpeaker, PresetRoom:
		// Cut lows and highs for a faint "speaker" sound; lift presence a
		// little so the voice stays clear over hours.
		HighPass(rate, 200).Process(pcm)
		LowPass(rate, min(7500, float64(rate)/2*0.9)).Process(pcm)
		Peaking(rate, 2500, 1.0, 2.5).Process(pcm)
		if p == PresetRoom {
			smallRoom(pcm, rate, 0.12)
		}
	}
}

// smallRoom adds a short, sparse reverb (a few early reflections and a
// damped feedback comb), wet at level wet.
func smallRoom(pcm []float32, rate int, wet float64) {
	taps := []struct {
		ms   float64
		gain float64
	}{{11, 0.5}, {17, 0.38}, {23, 0.3}, {31, 0.22}, {43, 0.15}}
	dry := append([]float32(nil), pcm...)
	for _, t := range taps {
		d := int(t.ms * float64(rate) / 1000)
		for i := d; i < len(pcm); i++ {
			pcm[i] += float32(wet * t.gain * float64(dry[i-d]))
		}
	}
}
