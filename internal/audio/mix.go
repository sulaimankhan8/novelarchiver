package audio

import "math/rand"

// Part is one clip to place in a block.
type Part struct {
	PCM     []float32
	GainDB  float64 // per-voice calibration
	Preset  Preset  // voice colouring (the System)
	PauseMs int     // silence after this part
}

// MixOptions shapes a block.
type MixOptions struct {
	Rate        int
	TrimDB      float64 // silence threshold for trimming clips (default -50 dBFS)
	GuardMs     int     // kept around trimmed speech (default 15)
	FadeMs      int     // join fades (default 8)
	RoomToneDB  float64 // pause fill level (default -62 dBFS); +Inf for digital silence
	JitterPct   float64 // random pause variation, e.g. 12 for ±12%
	Seed        int64   // jitter and room tone seed: same input, same block
	CeilingDB   float64 // limiter ceiling (default -1 dBFS)
	PauseFactor float64 // scales every pause (listener's "pause length"), default 1
}

func (o *MixOptions) defaults() {
	if o.Rate == 0 {
		o.Rate = 24000
	}
	if o.TrimDB == 0 {
		o.TrimDB = -50
	}
	if o.GuardMs == 0 {
		o.GuardMs = 15
	}
	if o.FadeMs == 0 {
		o.FadeMs = 8
	}
	if o.RoomToneDB == 0 {
		o.RoomToneDB = -62
	}
	if o.CeilingDB == 0 {
		o.CeilingDB = -1
	}
	if o.PauseFactor == 0 {
		o.PauseFactor = 1
	}
}

// Mixed is an assembled block.
type Mixed struct {
	PCM []float32
	// Starts[i] and Ends[i] are where part i's speech begins and ends, in
	// samples from the start of the block (the pause after it follows End).
	Starts, Ends []int
}

// Mix joins parts into one continuous block: trim, colour, gain, fade,
// pause with room tone, then limit.
func Mix(parts []Part, o MixOptions) Mixed {
	o.defaults()
	r := rand.New(rand.NewSource(o.Seed))
	var m Mixed
	for i, p := range parts {
		clip := append([]float32(nil), Trim(p.PCM, o.Rate, o.TrimDB, o.GuardMs)...)
		Apply(clip, o.Rate, p.Preset)
		Gain(clip, p.GainDB)
		Fade(clip, o.Rate, o.FadeMs, o.FadeMs)
		m.Starts = append(m.Starts, len(m.PCM))
		m.PCM = append(m.PCM, clip...)
		m.Ends = append(m.Ends, len(m.PCM))
		pause := float64(p.PauseMs) * o.PauseFactor
		if o.JitterPct > 0 {
			pause *= 1 + (r.Float64()*2-1)*o.JitterPct/100
		}
		n := int(pause * float64(o.Rate) / 1000)
		if n > 0 {
			m.PCM = append(m.PCM, RoomTone(n, o.RoomToneDB, o.Seed+int64(i)+1)...)
		}
	}
	Limit(m.PCM, o.Rate, o.CeilingDB, 80)
	return m
}
