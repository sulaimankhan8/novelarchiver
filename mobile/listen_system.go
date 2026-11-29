package mobile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/tts"
)

// SystemVoice is the phone's own text-to-speech, implemented in Java
// (SystemTts, over android.speech.tts.TextToSpeech). Synthesize writes text
// spoken in a role ("narrator" or "system") to a WAV file at path and
// returns when it is done.
type SystemVoice interface {
	Synthesize(role string, text string, path string) error
}

// SetSystemVoice offers the phone's voice to listen mode: it reads live on
// phones too slow for Phonon, or when chosen in Settings.
func (c *Core) SetSystemVoice(v SystemVoice) {
	if c.listen == nil || v == nil {
		return
	}
	c.listen.SystemEngine = func() (tts.Engine, error) {
		return &systemEngine{v: v, narrator: func() string { return c.svc.GetSettings().ListenNarrator }}, nil
	}
}

// systemEngine adapts SystemVoice to tts.Engine: the narrator role gets the
// phone's default voice; every other voice is the System (a different
// pitch, plus the usual speaker effect from the renderer).
type systemEngine struct {
	v        SystemVoice
	narrator func() string
	n        atomic.Int64
}

const systemRate = 24000

func (e *systemEngine) Name() string     { return listen.SystemEngineName }
func (e *systemEngine) Version() string  { return "1" }
func (e *systemEngine) Voices() []string { return []string{"narrator", "system"} }
func (e *systemEngine) SampleRate() int  { return systemRate }
func (e *systemEngine) Close() error     { return nil }

func (e *systemEngine) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	if err := ctx.Err(); err != nil {
		return tts.Audio{}, err
	}
	role := "system"
	if voice == e.narrator() || voice == "narrator" {
		role = "narrator"
	}
	dir := listen.VoicesDir()
	_ = os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, fmt.Sprintf("tts-%d.wav", e.n.Add(1)%4))
	if err := e.v.Synthesize(role, text, p); err != nil {
		return tts.Audio{}, fmt.Errorf("phone voice: %w", err)
	}
	pcm, rate, err := audio.ReadWAV(p)
	_ = os.Remove(p)
	if err != nil {
		return tts.Audio{}, fmt.Errorf("phone voice: %w", err)
	}
	return tts.Audio{PCM: audio.Resample(pcm, rate, systemRate)}, ctx.Err()
}
