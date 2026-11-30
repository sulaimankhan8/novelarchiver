package listen

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/tts"
)

// counting wraps an engine and counts real synthesis calls.
type counting struct {
	tts.Tone
	calls int
}

func (c *counting) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	c.calls++
	return c.Tone.Speak(ctx, voice, text)
}

func setup(t *testing.T) (*library.Store, *Renderer, *counting) {
	t.Helper()
	// Renders measure voice levels into the voices folder: never the real one.
	SetVoicesDir(t.TempDir())
	t.Cleanup(func() { SetVoicesDir("") })
	st, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &library.Book{Slug: "demo", Title: "Demo", Chapters: []library.Chapter{{Number: 1, Title: "Chapter 1", State: library.StateOK}}}
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	body := `<h1>Chapter 1: Status Open!</h1><p>"Status Open!" Alex said with excitement, and a blue window appeared before him.</p>` +
		`<p>******</p><p>Alex Stratos</p><p>Age: 17</p><p>Strength - 1</p><p>Luck - 3</p><p>******</p>`
	for i := 0; i < 12; i++ {
		body += `<p>He looked at the floating islands in the distance and thought about everything that had happened so far.</p>`
	}
	if err := st.WriteChapter("demo", 1, body); err != nil {
		t.Fatal(err)
	}
	eng := &counting{}
	r := &Renderer{Store: st, Engine: eng, Config: Config{Roles: Roles{Narrator: "A", System: "B"}, SystemPreset: audio.PresetSpeaker}}
	return st, r, eng
}

func TestRender(t *testing.T) {
	_, r, eng := setup(t)
	var got []Progress
	ch, err := r.Render(context.Background(), "demo", 1, func(p Progress) { got = append(got, p) })
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Complete || len(ch.Blocks) < 3 || len(got) != len(ch.Blocks) {
		t.Fatalf("complete=%v blocks=%d callbacks=%d", ch.Complete, len(ch.Blocks), len(got))
	}
	// Blocks ramp up: the first is only the opening clause.
	if ch.Blocks[0].DurationMs >= ch.Blocks[1].DurationMs || ch.Blocks[0].DurationMs > 6000 {
		t.Errorf("first block %d ms, second %d ms", ch.Blocks[0].DurationMs, ch.Blocks[1].DurationMs)
	}
	// Every sentence is placed, in order, inside its block, with blocks back to back.
	seen := map[int]bool{}
	offset := 0
	last := -1
	for _, b := range ch.Blocks {
		if b.StartMs != offset {
			t.Errorf("block %d starts at %d, want %d", b.Index, b.StartMs, offset)
		}
		offset += b.DurationMs
		pcm, rate, err := audio.ReadAudio(filepath.Join(r.ChapterDir("demo", 1), b.File))
		if err != nil || rate != 24000 || len(pcm)*1000/rate != b.DurationMs {
			t.Errorf("block %d file: %v, %d samples", b.Index, err, len(pcm))
		}
		for _, s := range b.Segs {
			if s.Start > s.End || s.End > b.DurationMs || s.ID < last {
				t.Errorf("block %d seg %+v out of order or range", b.Index, s)
			}
			last = s.ID
			seen[s.ID] = true
		}
	}
	if len(seen) != ch.Segments {
		t.Errorf("%d of %d segments placed", len(seen), ch.Segments)
	}
	first := eng.calls

	// A second render is a cache hit: no synthesis, same blocks.
	ch2, err := r.Render(context.Background(), "demo", 1, nil)
	if err != nil || eng.calls != first || ch2.Key != ch.Key {
		t.Errorf("re-render: calls %d -> %d, err %v", first, eng.calls, err)
	}
	// Clips are dropped once the chapter is complete: only blocks stay.
	if _, err := os.Stat(filepath.Join(r.ChapterDir("demo", 1), "clips")); !os.IsNotExist(err) {
		t.Errorf("clips kept after a complete render: %v", err)
	}
	// A different pause setting re-renders (and re-synthesizes) the chapter.
	r.Config.PauseFactor = 1.5
	ch3, err := r.Render(context.Background(), "demo", 1, nil)
	// The first render also measured the two voices' levels (two lines each).
	synth := first - 2*len(CalibrationText)
	if err != nil || eng.calls != first+synth || ch3.Key == ch.Key || ch3.DurationMs <= ch.DurationMs {
		t.Errorf("pause change: calls %d -> %d, duration %d -> %d", first, eng.calls, ch.DurationMs, ch3.DurationMs)
	}
	// The System lines went to voice B.
	if Roles(r.Config.Roles).voice(narrate.SpeakerSystem) != "B" {
		t.Error("system voice")
	}
}

// A cancelled render keeps its clips, so resuming doesn't re-synthesize them.
func TestResumeReusesClips(t *testing.T) {
	_, r, eng := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	stopAfter := 3
	r.Engine = &cancelling{counting: eng, after: stopAfter, cancel: cancel}
	if _, err := r.Render(ctx, "demo", 1, nil); err == nil {
		t.Fatal("expected the render to be cancelled")
	}
	r.Engine = eng
	before := eng.calls
	if _, err := r.Render(context.Background(), "demo", 1, nil); err != nil {
		t.Fatal(err)
	}
	full := eng.calls - before
	_, r2, eng2 := setup(t)
	if _, err := r2.Render(context.Background(), "demo", 1, nil); err != nil {
		t.Fatal(err)
	}
	if full >= eng2.calls {
		t.Errorf("resumed render made %d calls, a fresh one %d: clips weren't reused", full, eng2.calls)
	}
}

type cancelling struct {
	*counting
	after  int
	cancel context.CancelFunc
}

func (c *cancelling) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	if c.calls >= c.after {
		c.cancel()
	}
	return c.counting.Speak(ctx, voice, text)
}

func TestNoText(t *testing.T) {
	st, r, _ := setup(t)
	b, _ := st.Load("demo")
	b.Chapters = append(b.Chapters, library.Chapter{Number: 2, Title: "Missing", State: library.StateOK})
	_ = st.Save(b)
	if _, err := r.Render(context.Background(), "demo", 2, nil); err != ErrNoText {
		t.Errorf("err = %v, want ErrNoText", err)
	}
	if _, err := os.Stat(r.ChapterDir("demo", 2)); err == nil {
		t.Error("no folder should be made for a chapter with no text")
	}
}

// A chapter saved before every FLAC frame said its sample rate is repaired
// when it's next opened: same sound, files a phone can seek in.
func TestOldAudioIsRepaired(t *testing.T) {
	st, r, eng := setup(t)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	s.Want("demo", 1)
	waitFor(t, "chapter ready", func() bool { return s.Status("demo", 1).State == "ready" })
	c := s.Status("demo", 1).Chapter
	if c.Audio != audioFormat {
		t.Fatalf("a new chapter has audio format %d", c.Audio)
	}
	// Make it look old, and damage nothing: the repair must be a no-op on
	// the sound and mark the chapter done.
	dir := r.ChapterDir("demo", 1)
	before, _, err := audio.ReadAudio(filepath.Join(dir, c.Blocks[0].File))
	if err != nil {
		t.Fatal(err)
	}
	c.Audio = 0
	if err := writeJSON(filepath.Join(dir, "blocks.json"), c); err != nil {
		t.Fatal(err)
	}
	calls := eng.calls
	if got := s.Status("demo", 1); got.State != "ready" || got.Chapter.Audio != audioFormat {
		t.Errorf("state %s, audio format %d", got.State, got.Chapter.Audio)
	}
	if saved, err := r.Load("demo", 1); err != nil || saved.Audio != audioFormat {
		t.Errorf("the repair wasn't saved: %v", err)
	}
	after, _, err := audio.ReadAudio(filepath.Join(dir, c.Blocks[0].File))
	if err != nil || len(after) != len(before) {
		t.Errorf("block 0: %d samples, was %d (%v)", len(after), len(before), err)
	}
	if eng.calls != calls {
		t.Error("the repair used the voice")
	}
	// A file that can't be repaired leaves the chapter as it is.
	c.Audio = 0
	_ = writeJSON(filepath.Join(dir, "blocks.json"), c)
	_ = os.WriteFile(filepath.Join(dir, c.Blocks[0].File), []byte("not audio"), 0o644)
	if got := s.Status("demo", 1); got.State != "ready" || got.Chapter.Audio != 0 {
		t.Errorf("damaged: state %s, audio format %d", got.State, got.Chapter.Audio)
	}
}
