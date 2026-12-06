package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

// Place is a position in a book: a chapter, and the line in it.
type Place struct {
	// Chapter is the chapter's number now; File is its ID, which still
	// finds it after the site renumbers.
	Chapter int `json:"chapter"`
	File    int `json:"file,omitempty"`
	// Para is the paragraph at the top of the screen (0-based) and Off how
	// far through its letters the top of the screen is, from 0 to 1.
	Para int     `json:"para,omitempty"`
	Off  float64 `json:"off,omitempty"`
	// Seg is the narration segment listen mode stopped at (0 = the start).
	Seg int `json:"seg,omitempty"`
	// Spoken is set when Seg is where you are, rather than Para and Off:
	// you listened after you last read.
	Spoken bool `json:"spoken,omitempty"`
}

// Reading is where the reader last stopped in a book, and which chapters
// have been read. It lives in its own file (reading.json), so a download
// saving book.json never overwrites it.
type Reading struct {
	Place
	At time.Time `json:"at"`
	// ListenedAt is when listen mode last saved its place in this book
	// (the shelf's "Continue listening").
	ListenedAt time.Time `json:"listenedAt,omitempty"`
	// Back is the place left by opening a chapter that isn't the next or
	// previous one. It stays until it's used or closed.
	Back *Place `json:"back,omitempty"`
	// Read lists the IDs of chapters read to the end, in order.
	Read []int `json:"read,omitempty"`
	// Marked is set once chapters read before read marks existed have
	// been given theirs.
	Marked bool `json:"marked,omitempty"`
}

// HasRead reports whether the chapter with this ID was read to the end.
func (r Reading) HasRead(id int) bool {
	i := sort.SearchInts(r.Read, id)
	return i < len(r.Read) && r.Read[i] == id
}

func (r *Reading) mark(id int, read bool) {
	i := sort.SearchInts(r.Read, id)
	has := i < len(r.Read) && r.Read[i] == id
	switch {
	case read && !has:
		r.Read = append(r.Read, 0)
		copy(r.Read[i+1:], r.Read[i:])
		r.Read[i] = id
	case !read && has:
		r.Read = append(r.Read[:i], r.Read[i+1:]...)
	}
}

func (s *Store) readingPath(slug string) string {
	return filepath.Join(s.dir(slug), "reading.json")
}

// Reading returns the saved reading place (zero if none).
func (s *Store) Reading(slug string) Reading {
	var r Reading
	if validSlug(slug) != nil {
		return r
	}
	if data, err := readShared(s.readingPath(slug)); err == nil {
		_ = json.Unmarshal(data, &r)
	}
	s.locate(slug, &r.Place)
	if r.Back != nil {
		s.locate(slug, r.Back)
		if r.Back.Chapter == 0 {
			r.Back = nil
		}
	}
	return r
}

// locate brings a place's chapter number up to date from its ID.
func (s *Store) locate(slug string, p *Place) {
	if p.File > 0 {
		p.Chapter = s.NumberOf(slug, p.File)
	}
}

// UpdateReading changes reading.json, with no other change in between.
func (s *Store) UpdateReading(slug string, f func(r *Reading)) error {
	if err := validSlug(slug); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(s.dir(slug), "book.json")); err != nil {
		return err
	}
	s.rmu.Lock()
	defer s.rmu.Unlock()
	r := s.Reading(slug)
	f(&r)
	for _, p := range []*Place{&r.Place, r.Back} {
		if p != nil && p.Chapter > 0 {
			p.File = s.FileID(slug, p.Chapter)
		}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return replaceFile(s.readingPath(slug), data)
}

// SetReading records the chapter that was opened. Opening the same chapter
// again keeps the line in it. Opening one that isn't the next or previous
// chapter keeps the old place in Back, unless an earlier one is there; and
// opening Back's chapter returns to its line.
func (s *Store) SetReading(slug string, chapter int) error {
	b, err := s.Load(slug)
	if err != nil {
		return err
	}
	near := neighbours(b, s.Reading(slug).Chapter, chapter)
	err = s.UpdateReading(slug, func(r *Reading) {
		r.At = time.Now()
		switch {
		case r.Chapter == chapter:
		case r.Back != nil && r.Back.Chapter == chapter:
			r.Place, r.Back = *r.Back, nil
		default:
			if r.Chapter > 0 && !near && r.Back == nil {
				old := r.Place
				r.Back = &old
			}
			r.Place = Place{Chapter: chapter}
		}
	})
	if err != nil {
		return err
	}
	if c := b.ByNumber(chapter); c != nil && c.New {
		return s.ClearNew(slug, c.ID())
	}
	return nil
}

// neighbours reports whether a and b are the same chapter, or next to each
// other in the list (skipping numbers the site doesn't have).
func neighbours(book *Book, a, b int) bool {
	if a == b {
		return true
	}
	lo, hi := min(a, b), max(a, b)
	for _, c := range book.Chapters {
		if c.Number > lo && c.Number < hi && c.State != StateGone {
			return false
		}
	}
	return true
}

// SetLine records the line being read in the current chapter. It does
// nothing when another chapter has been opened since.
func (s *Store) SetLine(slug string, chapter, para int, off float64) error {
	if para < 0 || off < 0 || off > 1 || off != off {
		return fmt.Errorf("bad place %d, %v", para, off)
	}
	return s.UpdateReading(slug, func(r *Reading) {
		if r.Chapter == chapter {
			r.Para, r.Off, r.Spoken, r.At = para, off, false, time.Now()
		}
	})
}

// SetListenPosition records the chapter and narration segment listen mode
// is at.
func (s *Store) SetListenPosition(slug string, chapter, seg int) error {
	return s.UpdateReading(slug, func(r *Reading) {
		if r.Chapter != chapter {
			r.Place = Place{Chapter: chapter}
		}
		r.Seg, r.Spoken = seg, true
		r.At = time.Now()
		r.ListenedAt = r.At
	})
}

// GoBack returns to the place kept in Back, and reports its chapter (0 if
// there was none). DropBack stays where you are instead.
func (s *Store) GoBack(slug string) (int, error) {
	ch := 0
	err := s.UpdateReading(slug, func(r *Reading) {
		if r.Back != nil {
			ch = r.Back.Chapter
			r.Place, r.Back, r.At = *r.Back, nil, time.Now()
		}
	})
	return ch, err
}

// DropBack forgets the place kept in Back.
func (s *Store) DropBack(slug string) error {
	return s.UpdateReading(slug, func(r *Reading) { r.Back = nil })
}

// MarkRead marks chapters from..to (numbers, inclusive) read or unread.
// Chapters marked read are no longer New.
func (s *Store) MarkRead(slug string, from, to int, read bool) error {
	b, err := s.Load(slug)
	if err != nil {
		return err
	}
	var ids []int
	for _, c := range b.Chapters {
		if c.Number >= from && c.Number <= to {
			ids = append(ids, c.ID())
		}
	}
	if len(ids) == 0 {
		return errors.New("no such chapter")
	}
	if err := s.UpdateReading(slug, func(r *Reading) {
		for _, id := range ids {
			r.mark(id, read)
		}
	}); err != nil || !read {
		return err
	}
	return s.ClearNew(slug, ids...)
}

// ClearNew takes the New label off these chapters (IDs), or off every
// chapter when none are given.
func (s *Store) ClearNew(slug string, ids ...int) error {
	b, err := s.Load(slug)
	if err != nil {
		return err
	}
	if b.NewCount() == 0 {
		return nil
	}
	want := map[int]bool{}
	for _, id := range ids {
		want[id] = true
	}
	changed := false
	for _, c := range b.Chapters {
		changed = changed || c.New && (len(ids) == 0 || want[c.ID()])
	}
	if !changed {
		return nil
	}
	_, err = s.Update(slug, func(b *Book) error {
		for i := range b.Chapters {
			if c := &b.Chapters[i]; len(ids) == 0 || want[c.ID()] {
				c.New = false
			}
		}
		return nil
	})
	return err
}

// Schema is the current version of book.json.
//
//	0: before chapter IDs, read marks and Keep up to date
//	2: now
const Schema = 2

// Migrate brings a book saved by an older version up to date. It only
// fills in what the old version didn't record: no file is moved, and
// nothing becomes waiting to download.
func (s *Store) Migrate(slug string) error {
	b, err := s.Load(slug)
	if err != nil || b.Schema >= Schema {
		return err
	}
	// Read marks first: if this stops half way, it all runs again.
	if r := s.Reading(slug); !r.Marked {
		if err := s.UpdateReading(slug, func(r *Reading) {
			last := 0
			if len(b.Chapters) > 0 {
				last = b.Chapters[len(b.Chapters)-1].Number
			}
			for _, c := range b.Chapters {
				if r.Chapter > 0 && (c.Number < r.Chapter || c.Number == r.Chapter && r.Chapter >= last) {
					r.mark(c.ID(), true)
				}
			}
			r.Marked = true
		}); err != nil {
			return err
		}
	}
	place := s.Reading(slug).Chapter
	_, err = s.Update(slug, func(b *Book) error {
		if b.Schema >= Schema {
			return nil
		}
		b.Schema = Schema
		b.NextID = b.FirstUnusedID()
		if b.TOCMode == "crawl" {
			// Whether the rest was wanted isn't known, and it could be
			// thousands of chapters: ask instead of following them.
			b.NextURL, b.KeepUp = b.Vars["crawlNext"], false
		} else {
			b.KeepUp = newestFreeSaved(b)
		}
		if at, err := time.Parse(time.RFC3339, b.Vars["autoTriedAt"]); err == nil {
			b.AutoTriedAt = at
		}
		// The old label covered the last lastNew chapters.
		n, _ := strconv.Atoi(b.Vars["lastNew"])
		for i := len(b.Chapters) - 1; i >= 0 && n > 0; i, n = i-1, n-1 {
			if c := &b.Chapters[i]; c.Number > place {
				c.New = true
			}
		}
		for _, k := range []string{"crawlNext", "autoTriedAt", "lastNew", "lastNewAt"} {
			delete(b.Vars, k)
		}
		return nil
	})
	return err
}

// newestFreeSaved reports whether the newest chapter anyone can read is
// saved: the sign that this book is being followed.
func newestFreeSaved(b *Book) bool {
	for i := len(b.Chapters) - 1; i >= 0; i-- {
		switch c := b.Chapters[i]; {
		case c.Removed, c.Locked, c.State == StateLocked, c.State == StateGone:
		default:
			return c.State == StateOK
		}
	}
	return false
}

// MigrateAll migrates every book, and returns the first error after trying
// them all.
func (s *Store) MigrateAll() error {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if !e.IsDir() || validSlug(e.Name()) != nil {
			continue
		}
		if err := s.Migrate(e.Name()); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = fmt.Errorf("%s: %w", e.Name(), err)
		}
	}
	return first
}
