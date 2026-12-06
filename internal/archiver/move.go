package archiver

import (
	"errors"
	"fmt"

	"novelarchiver/internal/lang"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// Changing a book's site: the same novel, read from somewhere else. Saved
// chapters, the place and read marks stay with their chapters. Only where
// new chapters come from changes.

// Move is what changing a book's site would do.
type Move struct {
	Site     string `json:"site"`
	Chapters int    `json:"chapters"` // on the new site
	Known    int    `json:"known"`    // in the book now
	Matched  int    `json:"matched"`
	// Extra are on the new site only. Missing are saved here but not found
	// there (they're kept); Dropped aren't saved and not found there.
	Extra   int `json:"extra"`
	Missing int `json:"missing"`
	Dropped int `json:"dropped"`
	// Place is the chapter being read, and PlaceThere its number on the
	// new site (0: no place yet).
	Place      int `json:"place,omitempty"`
	PlaceThere int `json:"placeThere,omitempty"`
	// Refused says why the site can't be changed ("" = it can). There is
	// always the choice of a separate copy.
	Refused string `json:"refused,omitempty"`
}

var errMove = errors.New("the site can't be changed")

// PlanMove works out what changing b to the novel n would do. places are
// the IDs of chapters that have to be matched for certain (the place, and
// the one to go back to).
func PlanMove(b *library.Book, n *source.Novel, places []int) (Move, *alignment) {
	m := Move{Site: n.SiteName, Chapters: len(n.Chapters)}
	refuse := func(why string) (Move, *alignment) {
		m.Refused = why
		return m, nil
	}
	code := func(l string) string {
		if lang.NeedsTranslation(l) {
			return lang.Norm(l)
		}
		return "en"
	}
	switch {
	case linkKey(n.URL) == linkKey(b.URL):
		return refuse("This book already comes from there.")
	case n.TOCMode != "list" || len(n.Chapters) == 0:
		return refuse(n.SiteName + " has no chapter list to compare with, so your place can’t be matched.")
	case b.TOCMode != "list":
		return refuse(siteName(b) + " has no chapter list to compare with, so your place can’t be matched.")
	case code(n.Language) != code(b.Language):
		return refuse("It’s in another language.")
	}

	var idx []int // chapters still listed by the site we're leaving
	var old, fresh []string
	for i, c := range b.Chapters {
		if c.Removed {
			continue
		}
		idx = append(idx, i)
		t := c.Title
		if c.TitleOriginal != "" {
			t = c.TitleOriginal
		}
		old = append(old, t)
	}
	for _, r := range n.Chapters {
		fresh = append(fresh, r.Title)
	}
	// Two sites often number the same chapters differently, so numbers
	// alone prove nothing: titles in the same order do, and what's between
	// them follows.
	part := newAlignment(old, fresh)
	part.byTitle(wordsKey)
	titled := part.count()
	part.byPosition()

	al := newAlignment(make([]string, len(b.Chapters)), fresh)
	for k, j := range part.match {
		if j >= 0 {
			al.pair(idx[k], j)
		}
	}
	m.Known, m.Matched = len(old), part.count()
	m.Extra = len(fresh) - m.Matched
	for i, c := range b.Chapters {
		switch {
		case al.match[i] >= 0 || c.Removed:
		case c.State == library.StateOK:
			m.Missing++
		default:
			m.Dropped++
		}
	}
	for k, id := range places {
		for i, c := range b.Chapters {
			if c.ID() != id {
				continue
			}
			j := al.match[i]
			if j < 0 && !c.Removed {
				return refuse("Can’t switch without losing your place.")
			}
			if k == 0 {
				m.Place = c.Number
				if j >= 0 {
					m.PlaceThere = n.Chapters[j].Number
				}
			}
		}
	}
	// A book that happens to share a few chapter titles isn't this one.
	if titled < 3 && titled < len(old) || m.Matched*2 < min(m.Known, m.Chapters) {
		return refuse("Too few chapters match. It may be a different book.")
	}
	return m, al
}

// ApplyMove changes b to the novel n, if PlanMove still allows it. Nothing
// becomes waiting to download.
func ApplyMove(b *library.Book, n *source.Novel, places []int) (*MergeInfo, error) {
	m, al := PlanMove(b, n, places)
	if m.Refused != "" {
		return nil, fmt.Errorf("%w: %s", errMove, m.Refused)
	}
	prev := &library.OldSource{SiteID: b.SiteID, SiteName: b.SiteName, URL: b.URL, Status: b.Status,
		CoverURL: b.CoverURL, FirstChapterURL: b.FirstChapterURL, Vars: b.Vars}
	for _, c := range b.Chapters {
		if !c.Removed {
			// Only what says where the chapter is, and which one it is.
			prev.Chapters = append(prev.Chapters, library.Chapter{Number: c.Number, File: c.ID(), Title: c.Title,
				URL: c.URL, Index: c.Index, Locked: c.Locked, AltURL: c.AltURL, TitleOriginal: c.TitleOriginal})
		}
	}
	info := &MergeInfo{}
	moveList(b, n.Chapters, al, info)
	b.SiteID, b.SiteName, b.URL, b.Vars = n.SiteID, n.SiteName, n.URL, n.Vars
	b.FirstChapterURL = n.FirstChapterURL
	if n.Cover != "" {
		b.CoverURL = n.Cover
	}
	if n.Status != "" {
		b.Status = n.Status
	}
	b.Previous = prev
	return info, nil
}

// moveList is applyList between two sites: what the old site said about a
// chapter (paid, missing, failed) says nothing about the new one.
func moveList(b *library.Book, refs []source.ChapterRef, al *alignment, info *MergeInfo) {
	for i := range b.Chapters {
		c := &b.Chapters[i]
		c.AltURL, c.Wanted = "", false
		if al.match[i] >= 0 {
			c.Locked = false
			if c.State != library.StateOK {
				c.State, c.Error = library.StatePending, ""
			}
		}
	}
	applyList(b, refs, al, info, false)
	b.Short = nil
}

// UndoMove changes b back to the site it came from. Chapters saved and
// progress made since are kept.
func UndoMove(b *library.Book) (*MergeInfo, error) {
	prev := b.Previous
	if prev == nil {
		return nil, errors.New("this book’s site hasn’t been changed")
	}
	at := map[int]int{} // chapter ID -> its place in the old list
	titles := make([]string, len(prev.Chapters))
	refs := make([]source.ChapterRef, len(prev.Chapters))
	for j, c := range prev.Chapters {
		at[c.ID()] = j
		titles[j] = c.Title
		if c.TitleOriginal != "" {
			titles[j] = c.TitleOriginal
		}
		refs[j] = source.ChapterRef{Number: c.Number, Title: titles[j], URL: c.URL, Index: c.Index, Locked: c.Locked}
	}
	al := newAlignment(make([]string, len(b.Chapters)), titles)
	for i, c := range b.Chapters {
		if j, ok := at[c.ID()]; ok {
			al.pair(i, j)
		}
	}
	info := &MergeInfo{}
	moveList(b, refs, al, info)
	was := map[string]library.Chapter{}
	for _, c := range prev.Chapters {
		was[chapterKey(c.URL, c.Index)] = c
	}
	for i := range b.Chapters {
		if c := &b.Chapters[i]; !c.Removed {
			old := was[chapterKey(c.URL, c.Index)]
			c.AltURL = old.AltURL
			// One that was dropped (it wasn't saved) gets its own ID back,
			// and with it its read mark. Nothing else can have that ID.
			c.SetID(old.ID())
		}
	}
	b.SiteID, b.SiteName, b.URL, b.Vars = prev.SiteID, prev.SiteName, prev.URL, prev.Vars
	b.Status, b.CoverURL, b.FirstChapterURL = prev.Status, prev.CoverURL, prev.FirstChapterURL
	b.Previous = nil
	return info, nil
}
