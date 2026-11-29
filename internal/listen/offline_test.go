package listen

import (
	"testing"

	"novelarchiver/internal/library"
)

// sixChapters makes chapters 1-6 of "demo" (all readable).
func sixChapters(t *testing.T, st *library.Store) {
	t.Helper()
	b, _ := st.Load("demo")
	for n := 2; n <= 6; n++ {
		b.Chapters = append(b.Chapters, library.Chapter{Number: n, Title: "Chapter", State: library.StateOK})
		_ = st.WriteChapter("demo", n, `<p>Chapter text that is short and plain, and then a little more of it.</p>`)
	}
	_ = st.Save(b)
}

func TestOfflineSurvivesRestartAndLimits(t *testing.T) {
	st, r, eng := setup(t)
	sixChapters(t, st)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	s.SetLimits(Limits{Chapters: 1})
	o, err := s.PrepareOffline("demo", 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Queued) != 4 || o.Queued[0] != 1 {
		t.Fatalf("queued = %v", o.Queued)
	}
	// Interrupt it after the first chapter: a new service picks the saved
	// queue up.
	waitFor(t, "a chapter ready", func() bool { st, _ := s.OfflineStatus("demo"); return st.Ready >= 1 })
	s.Close()
	s2 := NewService(st, r.Config)
	s2.SetEngine(eng)
	s2.SetLimits(Limits{Chapters: 1})
	defer s2.Close()
	s2.ResumeOffline()
	waitFor(t, "all 4 prepared", func() bool { st, _ := s2.OfflineStatus("demo"); return st.Ready == 4 && len(st.Queued) == 0 })
	// The cache limit (1 chapter) doesn't apply to them.
	s2.mu.Lock()
	s2.evictLocked()
	s2.mu.Unlock()
	if o, _ := s2.OfflineStatus("demo"); o.Ready != 4 || o.ReadyBytes == 0 {
		t.Fatalf("after eviction: %+v", o)
	}
	// Heard to the end: ordinary cache again (and the limit takes it).
	s2.Finished("demo", 1)
	s2.mu.Lock()
	s2.evictLocked()
	s2.mu.Unlock()
	if o, _ := s2.OfflineStatus("demo"); o.Ready != 3 {
		t.Errorf("after finishing chapter 1: ready %d", o.Ready)
	}
	// A budget too small for more is refused with the numbers.
	s2.PinBytes = 1
	if _, err := s2.PrepareOffline("demo", 6); err == nil {
		t.Error("over budget accepted")
	}
	s2.PinBytes = 0
	// Remove: released to the limits; Clear: gone.
	if o, _ := s2.RemoveOffline("demo"); o.Ready != 0 {
		t.Errorf("after remove: %+v", o)
	}
	if u := s2.ClearBookAudio("demo"); u.Chapters != 0 {
		t.Errorf("after clear: %+v", u)
	}
}
