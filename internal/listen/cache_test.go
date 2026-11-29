package listen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeChapter writes an audio folder of size bytes.
func fakeChapter(t *testing.T, root string, ref ChapterRef, size int, complete bool) {
	t.Helper()
	dir := filepath.Join(root, ref.Slug, "audio", fmt.Sprintf("%04d", ref.Chapter))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "block_000.wav"), make([]byte, size), 0o644)
	meta, _ := json.Marshal(map[string]any{"complete": complete})
	_ = os.WriteFile(filepath.Join(dir, "blocks.json"), meta, 0o644)
}

func newTestCache(root string, l Limits) *Cache {
	return NewCache(root, func(r ChapterRef) string {
		return filepath.Join(root, r.Slug, "audio", fmt.Sprintf("%04d", r.Chapter))
	}, l)
}

func exists(c *Cache, r ChapterRef) bool { _, err := os.Stat(c.dirFor(r)); return err == nil }

func TestCacheEvictionOrder(t *testing.T) {
	root := t.TempDir()
	c := newTestCache(root, Limits{Chapters: 3})
	ref := func(n int) ChapterRef { return ChapterRef{"book", n} }
	// Chapters 1..6 rendered in order (1 is the oldest).
	for n := 1; n <= 6; n++ {
		fakeChapter(t, root, ref(n), 1000, n != 4)
		c.Rendered(ref(n), n != 4)
		c.mu.Lock()
		c.entries[ref(n)].LastUsed = time.Now().Add(time.Duration(n-10) * time.Minute)
		c.mu.Unlock()
	}
	c.Finished(ref(5))                             // heard to the end: goes first despite being recent
	c.Touch(ref(1))                                // re-listened: now the most recent
	protected := map[ChapterRef]bool{ref(2): true} // playing
	removed := c.Evict(protected)
	// Order: finished (5), partial (4), then LRU among 3, 6, 1 -> 3.
	want := []ChapterRef{ref(5), ref(4), ref(3)}
	if fmt.Sprint(removed) != fmt.Sprint(want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	for _, r := range []ChapterRef{ref(1), ref(2), ref(6)} {
		if !exists(c, r) {
			t.Errorf("%v should be kept", r)
		}
	}
	if u := c.Usage(); u.Chapters != 3 || u.Bytes < 3000 {
		t.Errorf("usage = %+v", u)
	}
}

func TestCacheSizeLimitAndProtection(t *testing.T) {
	root := t.TempDir()
	c := newTestCache(root, Limits{Chapters: 100, Bytes: 2500})
	for n := 1; n <= 4; n++ {
		r := ChapterRef{"b", n}
		fakeChapter(t, root, r, 1000, true)
		c.Rendered(r, true)
		c.mu.Lock()
		c.entries[r].LastUsed = time.Now().Add(time.Duration(n) * time.Minute)
		c.mu.Unlock()
	}
	// Everything is protected except chapter 4: only it may go, and the
	// size limit can't be met — that's fine, protected chapters stay.
	prot := map[ChapterRef]bool{{"b", 1}: true, {"b", 2}: true, {"b", 3}: true}
	if removed := c.Evict(prot); len(removed) != 1 || removed[0] != (ChapterRef{"b", 4}) {
		t.Errorf("removed %v", removed)
	}
	if removed := c.Evict(nil); len(removed) != 1 || removed[0] != (ChapterRef{"b", 1}) {
		t.Errorf("then removed %v, want the oldest (1) to get under 2500 bytes", removed)
	}
	if u := c.Usage(); u.Bytes > 2500 {
		t.Errorf("over the size limit: %+v", u)
	}
	// Clear keeps only protected chapters, and empty audio folders go too.
	c.Clear(map[ChapterRef]bool{{"b", 2}: true})
	if u := c.Usage(); u.Chapters != 1 || !exists(c, ChapterRef{"b", 2}) {
		t.Errorf("after Clear: %+v", u)
	}
	c.Clear(nil)
	if _, err := os.Stat(filepath.Join(root, "b", "audio")); !os.IsNotExist(err) {
		t.Error("empty audio folder left behind")
	}
}

func TestCacheIndexRebuild(t *testing.T) {
	root := t.TempDir()
	fakeChapter(t, root, ChapterRef{"x", 7}, 500, true)
	fakeChapter(t, root, ChapterRef{"y", 12}, 700, false)
	_ = os.MkdirAll(filepath.Join(root, "y", "audio", "clips"), 0o755) // old layout: ignored
	c := newTestCache(root, DefaultLimits)
	u := c.Usage()
	if u.Chapters != 2 || u.Bytes < 1200 {
		t.Fatalf("rebuilt usage = %+v", u)
	}
	c.Touch(ChapterRef{"x", 7}) // writes the index (first save is immediate)
	c.mu.Lock()
	c.save(true)
	c.mu.Unlock()
	// A new Cache reads the index rather than rescanning; a damaged index is rebuilt.
	if u := newTestCache(root, DefaultLimits).Usage(); u.Chapters != 2 {
		t.Errorf("from index: %+v", u)
	}
	_ = os.WriteFile(filepath.Join(root, "audio-cache.json"), []byte("{not json"), 0o644)
	if u := newTestCache(root, DefaultLimits).Usage(); u.Chapters != 2 {
		t.Errorf("after damage: %+v", u)
	}
	// A chapter deleted behind the cache's back drops out of the index.
	_ = os.RemoveAll(filepath.Join(root, "x"))
	c2 := newTestCache(root, DefaultLimits)
	c2.Evict(nil)
	if u := c2.Usage(); u.Chapters != 1 {
		t.Errorf("after a book was deleted: %+v", u)
	}
}
