package tts

import (
	"context"
	"math"
	"strings"
	"time"
)

// Tone is a stand-in engine for tests and for machines with no voice pack:
// it "speaks" a soft tone whose length follows the text (about 15
// characters a second, like Phonon), with 100 ms of silence either side.
type Tone struct{ Rate int }

func (t Tone) rate() int {
	if t.Rate == 0 {
		return 24000
	}
	return t.Rate
}
func (Tone) Name() string      { return "tone" }
func (Tone) Version() string   { return "1" }
func (Tone) Voices() []string  { return []string{"A", "B"} }
func (t Tone) SampleRate() int { return t.rate() }
func (Tone) Close() error      { return nil }

func (t Tone) Speak(ctx context.Context, voice, text string) (Audio, error) {
	r := t.rate()
	secs := float64(len([]rune(strings.TrimSpace(text)))) / 15
	pad := r / 10
	pcm := make([]float32, pad+int(secs*float64(r))+pad)
	f := 220.0
	if voice == "B" {
		f = 330
	}
	for i := pad; i < len(pcm)-pad; i++ {
		pcm[i] = float32(0.2 * math.Sin(2*math.Pi*f*float64(i)/float64(r)))
	}
	return Audio{PCM: pcm, TTFA: time.Millisecond, Took: time.Millisecond}, ctx.Err()
}
