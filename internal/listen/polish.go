package listen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/voicepack"
)

// ---- auto-advance: skip chapters that can't be read aloud -----------------

// Listenable reports whether a chapter has text the voice can read: saved,
// and translated when the novel isn't in English.
func Listenable(b *library.Book, c library.Chapter) bool {
	return c.State == library.StateOK && (!b.Foreign() || c.Translated)
}

// NextListenable is the first chapter after ch that can be read aloud (0 if
// none), and the chapters passed over on the way.
func NextListenable(b *library.Book, ch int) (next int, skipped []library.Chapter) {
	for i, c := range b.Chapters {
		if c.Number != ch {
			continue
		}
		for _, n := range b.Chapters[i+1:] {
			if Listenable(b, n) {
				return n.Number, skipped
			}
			skipped = append(skipped, n)
		}
		return 0, skipped
	}
	return 0, nil
}

// SkipNotice is what the narrator says when auto-advance passes over
// chapters ("" when none are skipped), for example "Skipping chapter 12,
// which is locked on the site."
func SkipNotice(b *library.Book, skipped []library.Chapter, next int) string {
	if len(skipped) == 0 {
		return ""
	}
	if next == 0 {
		// Nothing left to read aloud: no point listing every chapter not
		// saved yet.
		return "That was the last chapter that can be read aloud."
	}
	why := func(c library.Chapter) string {
		switch {
		case c.State == library.StateOK && b.Foreign() && !c.Translated:
			return "translated yet"
		case c.Locked || c.State == library.StateLocked:
			return "locked on the site"
		default:
			return "downloaded"
		}
	}
	reason := why(skipped[0])
	for _, c := range skipped[1:] {
		if why(c) != reason {
			reason = "available"
		}
	}
	verb := func(one bool) string {
		if reason == "locked on the site" {
			if one {
				return "is"
			}
			return "are"
		}
		if one {
			return "isn't"
		}
		return "aren't"
	}
	var s string
	if len(skipped) == 1 {
		s = fmt.Sprintf("Skipping chapter %d, which %s %s.", skipped[0].Number, verb(true), reason)
	} else {
		s = fmt.Sprintf("Skipping chapters %d to %d, which %s %s.", skipped[0].Number, skipped[len(skipped)-1].Number, verb(false), reason)
	}
	return s
}

// ---- short spoken lines (notices) -------------------------------------------

// Say speaks a short line in the narrator's voice and returns it as WAV
// (auto-advance notices). Recent lines are kept in memory.
func (s *Service) Say(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 300 {
		return nil, errors.New("say: text must be 1-300 characters")
	}
	s.mu.Lock()
	voice := s.Config.Roles.Narrator
	s.mu.Unlock()
	return s.speakWAV("say|"+voice+"|"+text, voice, text)
}

// speakWAV speaks text in a voice as WAV, cached in memory under key.
func (s *Service) speakWAV(key, voice, text string) ([]byte, error) {
	s.mu.Lock()
	if b, ok := s.previews[key]; ok {
		s.mu.Unlock()
		return b, nil
	}
	err := s.ready()
	r := s.r
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	a, err := r.Engine.Speak(context.Background(), voice, text)
	if err != nil {
		return nil, err
	}
	rate := r.Engine.SampleRate()
	pcm := audio.Trim(a.PCM, rate, -50, 15)
	audio.Gain(pcm, r.config().GainDB[voice])
	var buf bytes.Buffer
	if err := audio.EncodeWAV(&buf, pcm, rate); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.previews == nil || len(s.previews) > 32 {
		s.previews = map[string][]byte{}
	}
	s.previews[key] = buf.Bytes()
	s.mu.Unlock()
	return buf.Bytes(), nil
}

// ---- loudness: every voice at the same level --------------------------------

// TargetLUFS is the integrated loudness each voice is calibrated to
// (spoken-word podcasts sit around -16 to -19).
const TargetLUFS = -18.0

// gainsPath holds measured offsets: "engine|version|voice" -> dB.
func gainsPath() string { return filepath.Join(VoicesDir(), "gains.json") }

// ensureGains measures the loudness of each voice in use once per engine
// version (a short reference passage) and sets its gain, so the narrator
// and the System sit at the same level whichever voices are picked. Runs
// on the render worker, before a render.
func (s *Service) ensureGains(r *Renderer) {
	cfg := r.config()
	r.ensureGains([]string{cfg.Roles.Narrator, cfg.Roles.System, cfg.Roles.Note})
	g := r.config().GainDB
	s.mu.Lock()
	s.Config.GainDB = g
	s.mu.Unlock()
}

// ensureGains measures each voice's level once per engine version (a
// reference passage) and stores it in gains.json, so every voice, cast
// characters included, plays at the same loudness.
func (r *Renderer) ensureGains(voices []string) {
	cfg := r.config()
	var missing []string
	for _, v := range voices {
		if v == "" {
			continue
		}
		if _, ok := cfg.GainDB[v]; !ok {
			missing = append(missing, v)
		}
	}
	if len(missing) == 0 {
		return
	}
	stored := map[string]float64{}
	if data, err := os.ReadFile(gainsPath()); err == nil {
		_ = json.Unmarshal(data, &stored)
	}
	prefix := r.Engine.Name() + "|" + r.Engine.Version() + "|"
	changed := false
	gains := map[string]float64{}
	for v, g := range cfg.GainDB {
		gains[v] = g
	}
	for _, v := range missing {
		g, ok := stored[prefix+v]
		if !ok {
			var err error
			g, err = measureGain(r, v)
			if err != nil {
				continue // try again next render; the voice plays as is
			}
			stored[prefix+v] = g
			changed = true
		}
		gains[v] = g
	}
	if changed {
		if data, err := json.MarshalIndent(stored, "", "  "); err == nil {
			_ = os.WriteFile(gainsPath(), data, 0o644)
		}
	}
	cfg = r.config()
	cfg.GainDB = gains
	r.SetConfig(cfg)
}

func measureGain(r *Renderer, voice string) (float64, error) {
	var all []float32
	rate := r.Engine.SampleRate()
	for _, line := range CalibrationText {
		a, err := r.Engine.Speak(context.Background(), voice, line)
		if err != nil {
			return 0, err
		}
		all = append(all, audio.Trim(a.PCM, rate, -50, 15)...)
	}
	g := audio.GainTo(all, rate, TargetLUFS)
	// A voice far off target is more likely a bad measurement than a
	// whisper or a shout: keep the correction modest.
	return math.Max(-12, math.Min(12, math.Round(g*10)/10)), nil
}

// ---- pause length ---------------------------------------------------------

// PauseFactor turns the pause-length setting into a multiplier.
func PauseFactor(setting string) float64 {
	switch setting {
	case "short":
		return 0.75
	case "long":
		return 1.35
	}
	return 1
}

func pauseFactor(c Config) float64 {
	if c.PauseFactor <= 0 {
		return 1
	}
	return c.PauseFactor
}

// SetPauses scales the pauses between sentences and paragraphs. Chapters
// rendered with other pauses render again when played.
func (s *Service) SetPauses(factor float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if factor <= 0 {
		factor = 1
	}
	if pauseFactor(s.Config) == factor {
		return
	}
	s.Config.PauseFactor = factor
	if s.r != nil {
		c := s.r.config()
		c.PauseFactor = factor
		s.r.SetConfig(c)
	}
	s.fresh = map[job]bool{}
}

// ---- removing the voice ---------------------------------------------------

// RemoveVoices deletes the downloaded voice (and, on Windows, the voice
// program) to free the space. Rendered audio stays; listening needs the
// download again.
func (s *Service) RemoveVoices() error {
	s.mu.Lock()
	if s.pack.cancel != nil {
		s.pack.cancel()
	}
	if s.cancel != nil {
		s.cancel()
	}
	host, engine := s.host, s.engine
	s.host, s.engine, s.r, s.voiceOK = nil, nil, nil, nil
	s.previews = nil
	s.fresh = map[job]bool{}
	s.errs = map[job]string{}
	s.Config.GainDB = nil
	s.mu.Unlock()
	if host != nil {
		_ = host.Close()
	}
	if engine != nil {
		_ = engine.Close()
	}
	var errs []error
	for _, p := range []voicepack.Pack{voicepack.Phonon(), voicepack.VoiceHost()} {
		dir := p.Dir(VoicesDir())
		for _, d := range []string{dir, dir + ".partial"} {
			if err := os.RemoveAll(d); err != nil {
				errs = append(errs, err)
			}
		}
	}
	_ = os.Remove(gainsPath())
	s.notifyPack()
	return errors.Join(errs...)
}
