package listen

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Rendered audio is a cache, never an archive: a 9-minute chapter is about
// 25 MB of WAV, so keeping every chapter of a long web novel would take tens
// of gigabytes, while rendering one again takes a few seconds of CPU.
// Cache keeps the most useful chapters and deletes the rest:
//
//  1. chapters already listened to the end go first, oldest first;
//  2. then partial renders nobody is waiting for (a cancelled prefetch);
//  3. then everything else, least recently used first;
//
// until both limits hold. The chapter playing, the one rendering and the
// next one (prefetched) are never deleted.
//
// The index is <library>/audio-cache.json; if it is missing or damaged it is
// rebuilt from the chapter folders on disk.

// Limits bound the cache. Whichever is reached first applies.
type Limits struct {
	Chapters int   `json:"chapters"` // chapters with audio, across all books
	Bytes    int64 `json:"bytes"`
}

// DefaultLimits keeps about the last 10 chapters.
var DefaultLimits = Limits{Chapters: 10, Bytes: 500 << 20}

// ChapterRef names one chapter of one book: by its number everywhere except
// inside the cache and the offline queue, which keep chapter IDs so audio
// stays with its chapter when a site renumbers.
type ChapterRef struct {
	Slug    string `json:"slug"`
	Chapter int    `json:"chapter"`
}

type cacheEntry struct {
	ChapterRef
	Bytes    int64     `json:"bytes"`
	LastUsed time.Time `json:"lastUsed"`
	Finished bool      `json:"finished,omitempty"` // listened to the end
	Complete bool      `json:"complete,omitempty"` // every block rendered
	// Pinned chapters were prepared for offline listening: the limits
	// above don't apply to them (they have their own budget) until they are
	// heard to the end or removed.
	Pinned bool `json:"pinned,omitempty"`
}

// Usage is what the Settings screen shows.
type Usage struct {
	Chapters int    `json:"chapters"`
	Bytes    int64  `json:"bytes"`
	Limits   Limits `json:"limits"`
	// Pinned is the part prepared for offline listening (in the totals).
	Pinned      int         `json:"pinned"`
	PinnedBytes int64       `json:"pinnedBytes"`
	Books       []BookUsage `json:"books"`
}

// BookUsage is one novel's share (Settings, "per novel").
type BookUsage struct {
	Slug        string `json:"slug"`
	Chapters    int    `json:"chapters"`
	Bytes       int64  `json:"bytes"`
	Pinned      int    `json:"pinned"`
	PinnedBytes int64  `json:"pinnedBytes"`
}

// Cache tracks and trims a library's rendered audio.
type Cache struct {
	root   string                  // library root
	dirFor func(ChapterRef) string // takes a chapter ID
	// toID and toNumber turn the caller's chapter numbers into IDs and
	// back (nil: they are the same).
	toID, toNumber func(ChapterRef) ChapterRef

	mu      sync.Mutex
	limits  Limits
	entries map[ChapterRef]*cacheEntry
	loaded  bool
	saved   time.Time
	dirty   bool
}

func (c *Cache) id(ref ChapterRef) ChapterRef {
	if c.toID == nil {
		return ref
	}
	return c.toID(ref)
}

func (c *Cache) number(ref ChapterRef) ChapterRef {
	if c.toNumber == nil {
		return ref
	}
	return c.toNumber(ref)
}

func (c *Cache) idSet(refs map[ChapterRef]bool) map[ChapterRef]bool {
	out := make(map[ChapterRef]bool, len(refs))
	for r, on := range refs {
		if on {
			out[c.id(r)] = true
		}
	}
	return out
}

// NewCache tracks audio under root (the library). dirFor returns a
// chapter's audio folder.
func NewCache(root string, dirFor func(ChapterRef) string, limits Limits) *Cache {
	return &Cache{root: root, dirFor: dirFor, limits: limits, entries: map[ChapterRef]*cacheEntry{}}
}

func (c *Cache) indexPath() string { return filepath.Join(c.root, "audio-cache.json") }

// SetLimits changes the limits (call Evict afterwards to apply them).
func (c *Cache) SetLimits(l Limits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limits = l
}

// load reads the index, or rebuilds it from disk. Callers hold c.mu.
func (c *Cache) load() {
	if c.loaded {
		return
	}
	c.loaded = true
	var list []*cacheEntry
	if data, err := os.ReadFile(c.indexPath()); err == nil && json.Unmarshal(data, &list) == nil {
		for _, e := range list {
			c.entries[e.ChapterRef] = e
		}
		return
	}
	c.rebuild()
}

var chapterDirRe = regexp.MustCompile(`^\d{4,}$`)

// rebuild scans <root>/<slug>/audio/<NNNN>/ folders. Callers hold c.mu.
func (c *Cache) rebuild() {
	c.entries = map[ChapterRef]*cacheEntry{}
	books, _ := os.ReadDir(c.root)
	for _, b := range books {
		if !b.IsDir() {
			continue
		}
		chs, _ := os.ReadDir(filepath.Join(c.root, b.Name(), "audio"))
		for _, d := range chs {
			if !d.IsDir() || !chapterDirRe.MatchString(d.Name()) {
				continue
			}
			n, _ := strconv.Atoi(d.Name())
			ref := ChapterRef{Slug: b.Name(), Chapter: n}
			e := &cacheEntry{ChapterRef: ref, Bytes: dirSize(c.dirFor(ref))}
			if st, err := os.Stat(filepath.Join(c.dirFor(ref), "blocks.json")); err == nil {
				e.LastUsed = st.ModTime()
				var meta struct {
					Complete bool `json:"complete"`
				}
				if data, err := os.ReadFile(filepath.Join(c.dirFor(ref), "blocks.json")); err == nil {
					_ = json.Unmarshal(data, &meta)
				}
				e.Complete = meta.Complete
			} else if st, err := d.Info(); err == nil {
				e.LastUsed = st.ModTime()
			}
			c.entries[ref] = e
		}
	}
	c.dirty = true
}

// save writes the index; at most once a minute unless forced. Callers
// hold c.mu.
func (c *Cache) save(force bool) {
	if !c.dirty || (!force && time.Since(c.saved) < time.Minute) {
		return
	}
	list := make([]*cacheEntry, 0, len(c.entries))
	for _, e := range c.entries {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].LastUsed.Before(list[j].LastUsed) })
	data, err := json.Marshal(list)
	if err != nil {
		return
	}
	tmp := c.indexPath() + ".tmp"
	if os.WriteFile(tmp, data, 0o644) == nil && os.Rename(tmp, c.indexPath()) == nil {
		c.saved, c.dirty = time.Now(), false
	}
}

func (c *Cache) entry(ref ChapterRef) *cacheEntry {
	e := c.entries[ref]
	if e == nil {
		e = &cacheEntry{ChapterRef: ref}
		c.entries[ref] = e
	}
	return e
}

// Rendered records a chapter whose render finished (or stopped).
func (c *Cache) Rendered(ref ChapterRef, complete bool) {
	ref = c.id(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	e := c.entry(ref)
	e.Bytes = dirSize(c.dirFor(ref))
	e.Complete = complete
	if e.LastUsed.IsZero() {
		e.LastUsed = time.Now()
	}
	c.dirty = true
	c.save(true)
}

// Touch records that a chapter is being listened to.
func (c *Cache) Touch(ref ChapterRef) {
	ref = c.id(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	e := c.entry(ref)
	e.LastUsed = time.Now()
	e.Finished = false
	c.dirty = true
	c.save(false)
}

// Finished records that a chapter was listened to the end: it is the
// first to go when space is needed.
func (c *Cache) Finished(ref ChapterRef) {
	ref = c.id(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	if e := c.entries[ref]; e != nil {
		e.Finished = true
		e.Pinned = false // offline audio, once heard, is ordinary cache again
		c.dirty = true
		c.save(true)
	}
}

// Pin keeps a rendered chapter for offline listening.
func (c *Cache) Pin(ref ChapterRef) {
	ref = c.id(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	e := c.entry(ref)
	if e.Bytes == 0 {
		e.Bytes = dirSize(c.dirFor(ref))
	}
	e.Pinned = true
	e.Finished = false
	c.dirty = true
	c.save(true)
}

// Unpin releases a book's offline chapters to the normal limits.
func (c *Cache) Unpin(slug string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	for _, e := range c.entries {
		if e.Slug == slug && e.Pinned {
			e.Pinned = false
			c.dirty = true
		}
	}
	c.save(true)
}

// IsPinned reports whether a chapter is kept for offline listening.
func (c *Cache) IsPinned(ref ChapterRef) bool {
	ref = c.id(ref)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	e := c.entries[ref]
	return e != nil && e.Pinned
}

// Usage reports the cache's size.
func (c *Cache) Usage() Usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	u := Usage{Limits: c.limits}
	books := map[string]*BookUsage{}
	for _, e := range c.entries {
		u.Chapters++
		u.Bytes += e.Bytes
		b := books[e.Slug]
		if b == nil {
			b = &BookUsage{Slug: e.Slug}
			books[e.Slug] = b
		}
		b.Chapters++
		b.Bytes += e.Bytes
		if e.Pinned {
			u.Pinned++
			u.PinnedBytes += e.Bytes
			b.Pinned++
			b.PinnedBytes += e.Bytes
		}
	}
	for _, b := range books {
		u.Books = append(u.Books, *b)
	}
	sort.Slice(u.Books, func(i, j int) bool { return u.Books[i].Bytes > u.Books[j].Bytes })
	if u.Books == nil {
		u.Books = []BookUsage{}
	}
	return u
}

// ClearBook deletes one novel's audio (offline chapters included), except
// protected chapters.
func (c *Cache) ClearBook(slug string, protected map[ChapterRef]bool) []ChapterRef {
	protected = c.idSet(protected)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	var removed []ChapterRef
	for ref := range c.entries {
		if ref.Slug != slug || protected[ref] {
			continue
		}
		if err := os.RemoveAll(c.dirFor(ref)); err != nil {
			continue
		}
		removeIfEmpty(filepath.Dir(c.dirFor(ref)))
		delete(c.entries, ref)
		removed = append(removed, c.number(ref))
		c.dirty = true
	}
	c.save(true)
	return removed
}

// Evict deletes chapters until the limits hold, never touching protected
// ones, and returns what it deleted.
func (c *Cache) Evict(protected map[ChapterRef]bool) []ChapterRef {
	return c.evict(protected, false)
}

// Clear deletes all cached audio except protected chapters.
func (c *Cache) Clear(protected map[ChapterRef]bool) []ChapterRef {
	return c.evict(protected, true)
}

func (c *Cache) evict(protected map[ChapterRef]bool, all bool) []ChapterRef {
	protected = c.idSet(protected)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	var total int64
	count := 0
	for ref, e := range c.entries {
		if _, err := os.Stat(c.dirFor(ref)); err != nil {
			delete(c.entries, ref) // deleted behind our back (e.g. the book was removed)
			c.dirty = true
			continue
		}
		if e.Pinned && !all {
			continue // offline chapters have their own budget
		}
		total += e.Bytes
		count++
	}
	cands := make([]*cacheEntry, 0, len(c.entries))
	for ref, e := range c.entries {
		if !protected[ref] && (all || !e.Pinned) {
			cands = append(cands, e)
		}
	}
	rank := func(e *cacheEntry) int {
		switch {
		case e.Finished:
			return 0
		case !e.Complete:
			return 1
		}
		return 2
	}
	sort.Slice(cands, func(i, j int) bool {
		if ri, rj := rank(cands[i]), rank(cands[j]); ri != rj {
			return ri < rj
		}
		return cands[i].LastUsed.Before(cands[j].LastUsed)
	})
	var removed []ChapterRef
	for _, e := range cands {
		overCount := c.limits.Chapters > 0 && count > c.limits.Chapters
		overBytes := c.limits.Bytes > 0 && total > c.limits.Bytes
		if !all && !overCount && !overBytes {
			break
		}
		if err := os.RemoveAll(c.dirFor(e.ChapterRef)); err != nil {
			continue // in use right now; try again next time
		}
		removeIfEmpty(filepath.Dir(c.dirFor(e.ChapterRef)))
		delete(c.entries, e.ChapterRef)
		count--
		total -= e.Bytes
		removed = append(removed, c.number(e.ChapterRef))
		c.dirty = true
	}
	c.save(true)
	return removed
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

func removeIfEmpty(dir string) {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}

// String is for logs.
func (r ChapterRef) String() string { return fmt.Sprintf("%s/%d", r.Slug, r.Chapter) }
