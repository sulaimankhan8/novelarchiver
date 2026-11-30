package listen

import (
	"context"
	"os"
	"testing"
	"time"

	"novelarchiver/internal/library"
	"novelarchiver/internal/tts"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 3000; i++ { // up to 30 s (the race detector is slow)
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestServiceRendersAndPrefetches(t *testing.T) {
	st, r, eng := setup(t)
	// A second chapter to prefetch.
	b, _ := st.Load("demo")
	b.Chapters = append(b.Chapters, library.Chapter{Number: 2, Title: "Chapter 2", State: library.StateOK})
	_ = st.Save(b)
	_ = st.WriteChapter("demo", 2, `<p>The second chapter begins here.</p><p>It is short.</p>`)

	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	if got := s.Status("demo", 1).State; got != "queued" {
		t.Errorf("before Want: %s", got)
	}
	s.Want("demo", 1)
	waitFor(t, "chapter 1 ready", func() bool { return s.Status("demo", 1).State == "ready" })
	waitFor(t, "chapter 2 prefetched", func() bool {
		st := s.Status("demo", 2)
		if st.State == "error" {
			t.Fatalf("chapter 2: %s", st.Error)
		}
		return st.State == "ready"
	})
	st1 := s.Status("demo", 1)
	if st1.Chapter == nil || !st1.Chapter.Complete || len(st1.Chapter.Blocks) == 0 {
		t.Fatalf("status = %+v", st1)
	}
	if p, err := s.BlockPath("demo", 1, st1.Chapter.Blocks[0].File); err != nil || p == "" {
		t.Errorf("BlockPath: %v", err)
	}
	if _, err := s.BlockPath("demo", 1, "../../book.json"); err == nil {
		t.Error("BlockPath must refuse other files")
	}
	sc, err := s.Script("demo", 1)
	if err != nil || len(sc.Segments) != st1.Chapter.Segments {
		t.Errorf("Script: %v", err)
	}
}

func TestServiceNoVoice(t *testing.T) {
	st, r, _ := setup(t)
	s := NewService(st, r.Config)
	s.Find = func() (string, string, error) { return "", "", errNoPack }
	s.Want("demo", 1)
	if got := s.Status("demo", 1); got.State != "novoice" || got.Error == "" {
		t.Errorf("status = %+v", got)
	}
}

var errNoPack = errString("the Phonon voice pack is not installed")

type errString string

func (e errString) Error() string { return string(e) }

// Listening moves on: older chapters' audio is deleted, the current and
// next chapter are kept, and a deleted chapter simply renders again.
func TestServiceKeepsOnlyRecentChapters(t *testing.T) {
	st, r, eng := setup(t)
	b, _ := st.Load("demo")
	for n := 2; n <= 4; n++ {
		b.Chapters = append(b.Chapters, library.Chapter{Number: n, Title: "Chapter", State: library.StateOK})
		_ = st.WriteChapter("demo", n, `<p>Chapter text that is long enough to be a sentence.</p>`)
	}
	_ = st.Save(b)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	s.SetLimits(Limits{Chapters: 2})

	s.Want("demo", 1)
	waitFor(t, "ch 1 and prefetched ch 2", func() bool {
		return s.Status("demo", 1).State == "ready" && s.Status("demo", 2).State == "ready"
	})
	s.Finished("demo", 1)
	s.Want("demo", 3)
	waitFor(t, "ch 3 and prefetched ch 4", func() bool {
		return s.Status("demo", 3).State == "ready" && s.Status("demo", 4).State == "ready"
	})
	if u := s.Usage(); u.Chapters != 2 {
		t.Errorf("usage = %+v, want 2 chapters", u)
	}
	for n, kept := range map[int]bool{1: false, 2: false, 3: true, 4: true} {
		_, err := os.Stat(r.ChapterDir("demo", n))
		if (err == nil) != kept {
			t.Errorf("chapter %d: kept=%v, want %v", n, err == nil, kept)
		}
	}
	// Going back to chapter 1 renders it again.
	s.Want("demo", 1)
	waitFor(t, "ch 1 again", func() bool { return s.Status("demo", 1).State == "ready" })
	// Clear keeps only what's in use (1 and its next chapter, 2).
	s.ClearAudio()
	if u := s.Usage(); u.Chapters > 2 {
		t.Errorf("after ClearAudio: %+v", u)
	}
}

// slowTone takes wall time in proportion to the audio it makes.
type slowTone struct {
	tts.Tone
	rtf float64
}

func (s slowTone) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	a, err := s.Tone.Speak(ctx, voice, text)
	time.Sleep(time.Duration(float64(len(a.PCM)) / float64(s.SampleRate()) * s.rtf * float64(time.Second)))
	return a, err
}

func TestStatusReportsSpeedAndLength(t *testing.T) {
	st, r, _ := setup(t)
	s := NewService(st, r.Config)
	s.SetEngine(slowTone{rtf: 0.03}) // about 33x faster than real time
	defer s.Close()
	s.Want("demo", 1)
	var speed float64
	var est int
	sawWait := false
	waitFor(t, "chapter ready", func() bool {
		x := s.StatusAt("demo", 1, 0, 1)
		if x.State == "rendering" && x.Speed > 0 {
			speed, est = x.Speed, x.EstMs
			// Far ahead of playback: nothing to wait for once a little is ready.
			if !x.Play && x.Chapter != nil && x.Chapter.DurationMs > 3000 {
				sawWait = true
			}
		}
		return x.State == "ready"
	})
	final := s.Status("demo", 1).Chapter.DurationMs
	if speed < 5 || speed > 40 {
		t.Errorf("speed %.1f, want about 33 (less the mixing)", speed)
	}
	if est < final*3/4 || est > final*5/4 {
		t.Errorf("estimated %d ms, the chapter is %d ms", est, final)
	}
	if sawWait {
		t.Error("a device far faster than playback was told to wait")
	}
	if x := s.StatusAt("demo", 1, 0, 1); !x.Play || x.Pct != 100 {
		t.Errorf("a ready chapter: play=%v pct=%d", x.Play, x.Pct)
	}
}
