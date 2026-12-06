package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// ID is the number in the chapter's file names. Unlike Number it never
// changes.
func (c Chapter) ID() int {
	if c.File > 0 {
		return c.File
	}
	return c.Number
}

// SetID stores an ID, leaving it out of book.json when it is just Number.
func (c *Chapter) SetID(id int) {
	c.File = id
	if id == c.Number {
		c.File = 0
	}
}

// ByID finds a chapter by its ID (nil if there's none).
func (b *Book) ByID(id int) *Chapter {
	for i := range b.Chapters {
		if b.Chapters[i].ID() == id {
			return &b.Chapters[i]
		}
	}
	return nil
}

// ByNumber finds a chapter by its number (nil if there's none).
func (b *Book) ByNumber(num int) *Chapter {
	for i := range b.Chapters {
		if b.Chapters[i].Number == num {
			return &b.Chapters[i]
		}
	}
	return nil
}

// WantedCount is how many chapters are waiting to download.
func (b *Book) WantedCount() int {
	n := 0
	for _, c := range b.Chapters {
		if c.Wanted {
			n++
		}
	}
	return n
}

// NewCount is how many chapters checks have found and nobody has opened.
func (b *Book) NewCount() int {
	n := 0
	for _, c := range b.Chapters {
		if c.New {
			n++
		}
	}
	return n
}

// FirstUnusedID is the first ID no chapter of the book has ever had.
func (b *Book) FirstUnusedID() int {
	next := max(b.NextID, 1)
	for _, c := range b.Chapters {
		next = max(next, c.ID()+1)
	}
	return next
}

// idCache remembers which chapters' IDs differ from their numbers. Most
// books have none, so most entries are empty.
type idCache struct {
	mu    sync.Mutex
	books map[string]idMap
}

type idMap struct {
	mod      time.Time
	size     int64
	toID     map[int]int // number -> ID; nil when every ID is its number
	toNumber map[int]int
}

func (c *idCache) forget(slug string) {
	c.mu.Lock()
	delete(c.books, slug)
	c.mu.Unlock()
}

func (s *Store) idMapOf(slug string) idMap {
	st, err := os.Stat(filepath.Join(s.dir(slug), "book.json"))
	if err != nil {
		return idMap{}
	}
	s.ids.mu.Lock()
	m, ok := s.ids.books[slug]
	s.ids.mu.Unlock()
	if ok && m.mod.Equal(st.ModTime()) && m.size == st.Size() {
		return m
	}
	b, err := s.Load(slug)
	if err != nil {
		return idMap{}
	}
	m = idMap{mod: st.ModTime(), size: st.Size()}
	moved := false
	for _, c := range b.Chapters {
		moved = moved || c.ID() != c.Number
	}
	if moved {
		m.toID, m.toNumber = map[int]int{}, map[int]int{}
		for _, c := range b.Chapters {
			m.toID[c.Number], m.toNumber[c.ID()] = c.ID(), c.Number
		}
	}
	s.ids.mu.Lock()
	if s.ids.books == nil {
		s.ids.books = map[string]idMap{}
	}
	s.ids.books[slug] = m
	s.ids.mu.Unlock()
	return m
}

// FileID is the ID of the chapter that now has this number.
func (s *Store) FileID(slug string, num int) int {
	if id, ok := s.idMapOf(slug).toID[num]; ok {
		return id
	}
	return num
}

// NumberOf is the number the chapter with this ID has now (0 if the book
// no longer has it).
func (s *Store) NumberOf(slug string, id int) int {
	m := s.idMapOf(slug)
	if m.toNumber == nil {
		return id
	}
	return m.toNumber[id]
}

// OnRenumber adds f to what is told when a book's chapter numbers change.
// Set it up before any job starts.
func (s *Store) OnRenumber(f func(slug string)) { s.renumbered = append(s.renumbered, f) }

// Renumbered tells everyone that a book's chapter numbers changed. Call it
// after the book is saved.
func (s *Store) Renumbered(slug string) {
	for _, f := range s.renumbered {
		f(slug)
	}
}

// replaceFile writes a file through a temporary one, so whatever was there
// stays whole until the new contents are safely on disk.
func replaceFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := writeSynced(tmp, data); err != nil {
		_ = os.Remove(tmp) // a full disk leaves part of it
		return err
	}
	return renameShared(tmp, path)
}

// ReplaceFile and ReadShared are replaceFile and readShared for the rest of
// the app's files.
func ReplaceFile(path string, data []byte) error { return replaceFile(path, data) }

// ReadShared reads a file that may be being replaced.
func ReadShared(path string) ([]byte, error) { return readShared(path) }

// Windows refuses to replace or open a file for the moment another thread
// has it open, so both wait briefly and try again.
func renameShared(from, to string) error {
	var err error
	for i := 0; i < 25; i++ {
		if err = os.Rename(from, to); err == nil || !sharingError(err) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

func readShared(path string) ([]byte, error) {
	var data []byte
	var err error
	for i := 0; i < 25; i++ {
		if data, err = os.ReadFile(path); err == nil || !sharingError(err) {
			return data, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return data, err
}

func sharingError(err error) bool {
	return runtime.GOOS == "windows" && !errors.Is(err, fs.ErrNotExist)
}

// writeSynced writes a file and flushes it to disk before it is renamed
// into place, so a crash or power loss never leaves an empty book.json.
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
