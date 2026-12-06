package library

import (
	"maps"
	"os"
	"sync"
	"time"
)

// bookCache keeps the last few books used, already read. A download reads
// and saves its book for every chapter, and reading a few thousand chapters
// from JSON each time costs far more than the rest of that put together.
// An entry is used only while book.json is the same file it was read from.
type bookCache struct {
	mu    sync.Mutex
	books map[string]*cachedBook
	tick  int64
}

type cachedBook struct {
	mod  time.Time
	size int64
	book *Book // never changed: callers get copies
	used int64
}

// cachedBooks is how many books are kept (up to 3 download at once).
const cachedBooks = 5

func (c *bookCache) get(slug string, st os.FileInfo) *Book {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.books[slug]
	if e == nil || !e.mod.Equal(st.ModTime()) || e.size != st.Size() {
		return nil
	}
	c.tick++
	e.used = c.tick
	return e.book.clone()
}

func (c *bookCache) put(slug string, st os.FileInfo, b *Book) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.books == nil {
		c.books = map[string]*cachedBook{}
	}
	c.tick++
	c.books[slug] = &cachedBook{mod: st.ModTime(), size: st.Size(), book: b.clone(), used: c.tick}
	if len(c.books) > cachedBooks {
		oldest := slug
		for s, e := range c.books {
			if e.used < c.books[oldest].used {
				oldest = s
			}
		}
		delete(c.books, oldest)
	}
}

func (c *bookCache) forget(slug string) {
	c.mu.Lock()
	delete(c.books, slug)
	c.mu.Unlock()
}

// clone copies everything about a book that code changes in place. Previous
// is only ever replaced as a whole, so it can be shared.
func (b *Book) clone() *Book {
	c := *b
	c.Chapters = append([]Chapter(nil), b.Chapters...)
	c.Vars = maps.Clone(b.Vars)
	c.Names = maps.Clone(b.Names)
	if b.Short != nil {
		s := *b.Short
		c.Short = &s
	}
	return &c
}
