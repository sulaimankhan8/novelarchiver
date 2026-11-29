package listen

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/tts"
	"novelarchiver/internal/voicepack"
)

func TestNextListenableAndNotice(t *testing.T) {
	b := &library.Book{Chapters: []library.Chapter{
		{Number: 1, State: library.StateOK},
		{Number: 2, State: library.StateLocked, Locked: true},
		{Number: 3, State: library.StateOK},
		{Number: 4, State: library.StateFailed},
		{Number: 5, State: ""},
		{Number: 6, State: library.StateOK},
		{Number: 7, State: library.StateFailed},
	}}
	cases := []struct {
		ch, next int
		note     string
	}{
		{1, 3, "Skipping chapter 2, which is locked on the site."},
		{3, 6, "Skipping chapters 4 to 5, which aren't downloaded."},
		{6, 0, "That was the last chapter that can be read aloud."},
	}
	for _, c := range cases {
		next, skipped := NextListenable(b, c.ch)
		if next != c.next {
			t.Errorf("after %d: next = %d, want %d", c.ch, next, c.next)
		}
		if got := SkipNotice(b, skipped, next); got != c.note {
			t.Errorf("after %d: notice = %q, want %q", c.ch, got, c.note)
		}
	}
	// Nothing skipped: nothing said.
	b.Chapters = []library.Chapter{{Number: 1, State: library.StateOK}, {Number: 2, State: library.StateOK}}
	if n, sk := NextListenable(b, 1); n != 2 || SkipNotice(b, sk, n) != "" {
		t.Errorf("plain next = %d, %q", n, SkipNotice(b, sk, n))
	}
	// A novel being translated: untranslated chapters are skipped too.
	f := &library.Book{Language: "ko", Chapters: []library.Chapter{
		{Number: 1, State: library.StateOK, Translated: true},
		{Number: 2, State: library.StateOK},
		{Number: 3, State: library.StateOK, Translated: true},
	}}
	if n, sk := NextListenable(f, 1); n != 3 || SkipNotice(f, sk, n) != "Skipping chapter 2, which isn't translated yet." {
		t.Errorf("foreign: %d %q", n, SkipNotice(f, sk, n))
	}
}

func TestPauseFactorChangesBlocks(t *testing.T) {
	st, r, _ := setup(t)
	ch, err := r.Render(context.Background(), "demo", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	normal := ch.DurationMs
	r.SetConfig(Config{Roles: r.Config.Roles, SystemPreset: r.Config.SystemPreset, PauseFactor: PauseFactor("long")})
	if r.Fresh("demo", 1) {
		t.Fatal("a pause change must make the chapter stale")
	}
	ch, err = r.Render(context.Background(), "demo", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ch.DurationMs <= normal {
		t.Errorf("long pauses: %d ms, normal %d ms", ch.DurationMs, normal)
	}
	_ = st
	if PauseFactor("short") >= 1 || PauseFactor("normal") != 1 || PauseFactor("bogus") != 1 {
		t.Error("PauseFactor values")
	}
}

// loudTone is a Tone whose voice "B" is 12 dB louder than "A".
type loudTone struct{ tts.Tone }

func (l loudTone) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	a, err := l.Tone.Speak(ctx, voice, text)
	if voice == "B" {
		audio.Gain(a.PCM, 12)
	} else {
		audio.Gain(a.PCM, 0)
	}
	return a, err
}

func TestGainCalibration(t *testing.T) {
	st, r, _ := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	r.Engine = loudTone{}
	s := NewService(st, r.Config)
	s.SetEngine(r.Engine)
	defer s.Close()
	s.Want("demo", 1)
	waitFor(t, "ready", func() bool { return s.Status("demo", 1).State == "ready" })
	s.mu.Lock()
	g := s.Config.GainDB
	s.mu.Unlock()
	a, okA := g["A"]
	b, okB := g["B"]
	if !okA || !okB {
		t.Fatalf("gains = %v", g)
	}
	// B is 12 dB louder, so it gets about 12 dB less gain.
	if d := a - b; math.Abs(d-12) > 1 {
		t.Errorf("gain difference = %.1f dB, want about 12 (A %.1f, B %.1f)", d, a, b)
	}
	if _, err := os.Stat(gainsPath()); err != nil {
		t.Errorf("gains not stored: %v", err)
	}
	// A notice in the narrator's voice comes back as WAV.
	wav, err := s.Say("Skipping chapter 2, which isn't downloaded.")
	if err != nil || len(wav) < 1000 || string(wav[:4]) != "RIFF" {
		t.Errorf("Say: %d bytes, %v", len(wav), err)
	}
	if _, err := s.Say(strings.Repeat("x", 400)); err == nil {
		t.Error("Say must refuse long text")
	}
}

func TestRemoveVoices(t *testing.T) {
	st, r, eng := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	s := NewService(st, r.Config)
	s.OpenEngine = func(string) (tts.Engine, error) { return eng, nil }
	defer s.Close()
	installFakePack(t)
	if !s.PackStatus().Installed {
		t.Fatal("fake pack not installed")
	}
	if err := s.RemoveVoices(); err != nil {
		t.Fatal(err)
	}
	if s.PackStatus().Installed {
		t.Error("still installed after RemoveVoices")
	}
	if _, err := os.Stat(voicepack.Phonon().Dir(VoicesDir())); !os.IsNotExist(err) {
		t.Errorf("pack folder still there: %v", err)
	}
	if got := s.Status("demo", 1).State; got != "novoice" {
		t.Errorf("state after removal = %s", got)
	}
}
