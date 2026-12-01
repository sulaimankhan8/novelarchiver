package listen

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"novelarchiver/internal/library"
)

// Offline listening (Phase 6): prepare the next chapters of a novel ahead
// of time ("the next 20 chapters for a flight"). They render in the
// background after what you're listening to, are pinned outside the cache
// limits (their own budget), survive restarts (the queue is saved and an
// interrupted chapter resumes from its clips), and become ordinary cache
// once heard to the end.

// DefaultPinBytes is the space offline chapters may use (phones: 1 GB).
var DefaultPinBytes int64 = 2 << 30

// bytesPerChar estimates a chapter's FLAC size from its text: Phonon speaks
// about 15 characters a second, 48 kB/s as 16-bit mono at 24 kHz, and FLAC
// is a little over half of that.
const bytesPerChar = 1750

// OfflineStatus is the novel page's "Listen offline" view.
type OfflineStatus struct {
	Slug        string  `json:"slug"`
	Ready       int     `json:"ready"`       // chapters pinned and ready
	ReadyBytes  int64   `json:"readyBytes"`  // their size
	Queued      []int   `json:"queued"`      // still to prepare, in order
	Rendering   int     `json:"rendering"`   // the chapter being prepared now (0: none)
	From        int     `json:"from"`        // where "the next N" would start
	Estimates   []int   `json:"estimates"`   // offered counts: 10, 25, 50 (only as many as exist)
	EstBytes    []int64 `json:"estBytes"`    // and their sizes
	BudgetBytes int64   `json:"budgetBytes"` // what offline audio may use
	UsedBytes   int64   `json:"usedBytes"`   // what it uses, all novels
}

func (s *Service) offlinePath() string { return filepath.Join(s.Store.Root, "listen-offline.json") }

// loadOffline reads the saved queue once. Callers hold s.mu.
func (s *Service) loadOffline() {
	if s.offlineLoaded {
		return
	}
	s.offlineLoaded = true
	if data, err := os.ReadFile(s.offlinePath()); err == nil {
		_ = json.Unmarshal(data, &s.offline)
	}
}

// saveOffline writes the queue. Callers hold s.mu.
func (s *Service) saveOffline() {
	if len(s.offline) == 0 {
		_ = os.Remove(s.offlinePath())
		return
	}
	if data, err := json.Marshal(s.offline); err == nil {
		tmp := s.offlinePath() + ".tmp"
		if os.WriteFile(tmp, data, 0o644) == nil {
			_ = os.Rename(tmp, s.offlinePath())
		}
	}
}

// dequeueOffline drops a chapter (by number) from the queue. Callers hold
// s.mu.
func (s *Service) dequeueOffline(ref ChapterRef) bool {
	ref = s.Cache.id(ref)
	for i, r := range s.offline {
		if r == ref {
			s.offline = append(s.offline[:i], s.offline[i+1:]...)
			s.saveOffline()
			return true
		}
	}
	return false
}

func (s *Service) pinBudget() int64 {
	if s.PinBytes > 0 {
		return s.PinBytes
	}
	return DefaultPinBytes
}

var tagStrip = regexp.MustCompile(`<[^>]*>`)

// estimateChapter guesses a chapter's offline size from its text.
func (s *Service) estimateChapter(b *library.Book, ch int) int64 {
	var body string
	var err error
	if b.Foreign() {
		body, err = s.Store.ReadTranslation(b.Slug, ch)
	} else {
		body, err = s.Store.ReadChapter(b.Slug, ch)
	}
	if err != nil {
		return 0
	}
	return int64(len([]rune(tagStrip.ReplaceAllString(body, "")))) * bytesPerChar
}

// nextChapters lists up to n chapters that can be read aloud, from `from`.
func nextChapters(b *library.Book, from, n int) []int {
	var out []int
	for _, c := range b.Chapters {
		if len(out) >= n {
			break
		}
		if c.Number >= from && Listenable(b, c) {
			out = append(out, c.Number)
		}
	}
	return out
}

// startFrom is where "the next chapters" start: the chapter being read.
func (s *Service) startFrom(b *library.Book) int {
	if r := s.Store.Reading(b.Slug); r.Chapter > 0 {
		return r.Chapter
	}
	if len(b.Chapters) > 0 {
		return b.Chapters[0].Number
	}
	return 1
}

// OfflineStatus reports a novel's offline chapters and what more would cost.
func (s *Service) OfflineStatus(slug string) (OfflineStatus, error) {
	b, err := s.Store.Load(slug)
	if err != nil {
		return OfflineStatus{}, err
	}
	u := s.Cache.Usage()
	st := OfflineStatus{Slug: slug, From: s.startFrom(b), BudgetBytes: s.pinBudget(), UsedBytes: u.PinnedBytes,
		Queued: []int{}, Estimates: []int{}, EstBytes: []int64{}}
	for _, bk := range u.Books {
		if bk.Slug == slug {
			st.Ready, st.ReadyBytes = bk.Pinned, bk.PinnedBytes
		}
	}
	s.mu.Lock()
	s.loadOffline()
	for _, r := range s.offline {
		if n := s.Cache.number(r).Chapter; r.Slug == slug && n > 0 {
			st.Queued = append(st.Queued, n)
		}
	}
	if s.running != nil && s.running.slug == slug {
		for _, q := range st.Queued {
			if q == s.running.ch {
				st.Rendering = q
			}
		}
	}
	s.mu.Unlock()
	all := nextChapters(b, st.From, 50)
	for _, n := range []int{10, 25, 50} {
		if n > len(all) && (len(st.Estimates) > 0 && st.Estimates[len(st.Estimates)-1] >= len(all)) {
			break
		}
		cnt := n
		if cnt > len(all) {
			cnt = len(all)
		}
		var est int64
		for _, ch := range all[:cnt] {
			if !s.Cache.IsPinned(ChapterRef{slug, ch}) {
				est += s.estimateChapter(b, ch)
			}
		}
		st.Estimates = append(st.Estimates, cnt)
		st.EstBytes = append(st.EstBytes, est)
	}
	return st, nil
}

// PrepareOffline queues the next count chapters (from the one being read)
// to be rendered and kept for offline listening.
func (s *Service) PrepareOffline(slug string, count int) (OfflineStatus, error) {
	b, err := s.Store.Load(slug)
	if err != nil {
		return OfflineStatus{}, err
	}
	if count < 1 || count > 500 {
		return OfflineStatus{}, fmt.Errorf("prepare 1 to 500 chapters, not %d", count)
	}
	chs := nextChapters(b, s.startFrom(b), count)
	var need int64
	for _, ch := range chs {
		if !s.Cache.IsPinned(ChapterRef{slug, ch}) {
			need += s.estimateChapter(b, ch)
		}
	}
	if used := s.Cache.Usage().PinnedBytes; used+need > s.pinBudget() {
		return OfflineStatus{}, fmt.Errorf("that needs about %d MB, and offline audio can use %d MB more (it's using %d MB of %d MB)",
			need>>20, max(0, s.pinBudget()-used)>>20, used>>20, s.pinBudget()>>20)
	}
	s.mu.Lock()
	s.loadOffline()
	queued := map[ChapterRef]bool{}
	for _, r := range s.offline {
		queued[r] = true
	}
	for _, ch := range chs {
		ref := ChapterRef{slug, ch}
		if id := s.Cache.id(ref); !queued[id] && !s.Cache.IsPinned(ref) {
			s.offline = append(s.offline, id)
		}
	}
	s.saveOffline()
	if err := s.ready(); err != nil {
		s.mu.Unlock()
		return OfflineStatus{}, err
	}
	s.startLocked()
	s.mu.Unlock()
	return s.OfflineStatus(slug)
}

// RemoveOffline stops preparing a novel's chapters and releases the ones
// prepared to the normal cache limits.
func (s *Service) RemoveOffline(slug string) (OfflineStatus, error) {
	s.mu.Lock()
	s.loadOffline()
	kept := s.offline[:0]
	for _, r := range s.offline {
		if r.Slug != slug {
			kept = append(kept, r)
		}
	}
	s.offline = kept
	s.saveOffline()
	if s.running != nil && s.running.slug == slug && s.running.prefetch && s.running.id() != s.want.id() && s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.Cache.Unpin(slug)
	s.mu.Lock()
	s.evictLocked()
	s.mu.Unlock()
	return s.OfflineStatus(slug)
}

// ClearBookAudio deletes one novel's audio, offline chapters included
// (except what is playing or rendering now).
func (s *Service) ClearBookAudio(slug string) Usage {
	s.mu.Lock()
	s.loadOffline()
	kept := s.offline[:0]
	for _, r := range s.offline {
		if r.Slug != slug {
			kept = append(kept, r)
		}
	}
	s.offline = kept
	s.saveOffline()
	for _, r := range s.Cache.ClearBook(slug, s.protected()) {
		delete(s.fresh, job{slug: r.Slug, ch: r.Chapter})
	}
	s.mu.Unlock()
	return s.Usage()
}

// ResumeOffline starts preparing a saved queue after the app starts.
func (s *Service) ResumeOffline() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadOffline()
	if len(s.offline) == 0 || s.closed || s.ready() != nil {
		return
	}
	s.startLocked()
}

// WaitOffline blocks until the queue is empty or ctx ends (Android's
// charging job).
func (s *Service) WaitOffline(ctx context.Context) {
	for {
		s.mu.Lock()
		s.loadOffline()
		n := len(s.offline)
		s.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// pickOffline is the next offline chapter to render; chapters already
// rendered are pinned and dropped from the queue. Callers hold s.mu.
func (s *Service) pickOffline() (job, bool) {
	s.loadOffline()
	for len(s.offline) > 0 {
		ref := s.Cache.number(s.offline[0])
		if ref.Chapter == 0 { // the book no longer has it
			s.offline = s.offline[1:]
			s.saveOffline()
			continue
		}
		j := job{slug: ref.Slug, ch: ref.Chapter, prefetch: true}
		if _, failed := s.errs[j.id()]; failed {
			s.dequeueOffline(ref) // can't be rendered (no text): skip it
			continue
		}
		if s.isFresh(j) {
			s.Cache.Pin(ref)
			s.dequeueOffline(ref)
			continue
		}
		return j, true
	}
	return job{}, false
}
