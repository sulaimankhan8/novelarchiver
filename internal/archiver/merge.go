package archiver

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"novelarchiver/internal/lang"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// MergeInfo is what a fresh chapter list changed. Chapters are named by ID.
type MergeInfo struct {
	Created    bool  // the book wasn't in the library
	New        []int // chapters the site added
	NewLocked  int   // how many of those are paid
	Freed      []int // were paid, now free
	Renumbered bool  // chapters already known have other numbers now
}

// ListError means a chapter list can't be right, so nothing was changed.
type ListError struct {
	Site string
	// Links: the chapters are there, but their links all changed and their
	// titles don't say for certain which is which.
	Links bool
}

func (e *ListError) Error() string {
	if e.Links {
		return e.Site + " changed its chapter links, and they can't be matched to yours for certain. Nothing was changed."
	}
	return e.Site + "’s list looks incomplete. Nothing was changed."
}

// shortListWait is how long a suspiciously short list has to stay the same
// before it is believed (a site can take chapters down for good).
const shortListWait = 24 * time.Hour

// BookFromNovel merges a fresh discovery into the stored book (if any)
// without saving it.
func (a *Archiver) BookFromNovel(n *source.Novel) (*library.Book, error) {
	var b *library.Book
	if slug := a.Store.FindByURL(n.URL); slug != "" {
		var err error
		if b, err = a.Store.Load(slug); err != nil {
			return nil, err
		}
	} else {
		b = a.newBook(n)
	}
	if _, err := mergeNovel(b, n); err != nil {
		return nil, err
	}
	return b, nil
}

func (a *Archiver) newBook(n *source.Novel) *library.Book {
	name := n.Title
	if lang.NeedsTranslation(n.Language) {
		name = foreignSlug(n.SiteID, n.URL)
	}
	return &library.Book{Slug: a.Store.NewSlug(name), Schema: library.Schema}
}

// Merge puts a fresh discovery into the library and saves it: into the book
// called slug, or (slug "") into the book with the same link, or into a new
// one. change, if set, can adjust the book before it is saved.
//
// When the new chapter list can't be right it returns a *ListError and
// changes nothing.
func (a *Archiver) Merge(slug string, n *source.Novel, change func(b *library.Book, info *MergeInfo)) (*library.Book, *MergeInfo, error) {
	if slug == "" {
		a.createMu.Lock()
		defer a.createMu.Unlock()
		slug = a.Store.FindByURL(n.URL)
	}
	if slug == "" {
		b := a.newBook(n)
		info, err := mergeNovel(b, n)
		if err != nil {
			return nil, nil, err
		}
		info.Created = true
		if change != nil {
			change(b, info)
		}
		return b, info, a.Store.Save(b)
	}
	if err := a.Store.Migrate(slug); err != nil {
		return nil, nil, err
	}
	var info *MergeInfo
	var refused error
	b, err := a.Store.Update(slug, func(b *library.Book) error {
		info, refused = mergeNovel(b, n)
		if refused == nil && change != nil {
			change(b, info)
		}
		return nil // a refused list still saves that it was seen
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return nil, nil, err
	}
	if info.Renumbered {
		a.Store.Renumbered(slug)
	}
	return b, info, nil
}

// AfterCheck is Merge's change for "Check for new". It asks for chapters
// that failed (once per check) and, when keeping up, for what the check
// found: new chapters, and paid ones that are free now. Chapters that were
// already waiting stay waiting; nothing else is asked for.
func AfterCheck(b *library.Book, info *MergeInfo) {
	found := map[int]bool{}
	if b.KeepUp {
		for _, id := range append(append([]int{}, info.New...), info.Freed...) {
			found[id] = true
		}
	}
	tryPaid := b.KeepUp
	for i := range b.Chapters {
		c := &b.Chapters[i]
		switch {
		case c.State == library.StateFailed, found[c.ID()] && !c.Locked:
			c.Wanted = true
		case tryPaid && c.State == library.StateLocked && !c.Locked:
			// The site's list doesn't say what's paid: try the first one.
			c.Wanted, tryPaid = true, false
		}
	}
	b.CheckedAt = time.Now()
}

// mergeNovel updates b from a fresh discovery. When the chapter list can't
// be right, it returns a *ListError and only records that it saw the list.
func mergeNovel(b *library.Book, n *source.Novel) (*MergeInfo, error) {
	info := &MergeInfo{}
	switch {
	case n.TOCMode == "list":
		if err := mergeList(b, n, info); err != nil {
			return nil, err
		}
	case b.TOCMode == "list" && len(b.Chapters) > 0:
		// The site has a list; this time it couldn't be read.
		return nil, &ListError{Site: siteName(b)}
	}

	b.SiteID, b.SiteName = n.SiteID, n.SiteName
	if n.URL != "" {
		b.URL = n.URL
	}
	b.TOCMode, b.Vars = n.TOCMode, n.Vars
	keep := func(old *string, v string) {
		if strings.TrimSpace(v) != "" {
			*old = v
		}
	}
	if lang.NeedsTranslation(n.Language) {
		keep(&b.Status, lang.Status(n.Status))
		if b.OriginalTitle == n.Title && b.Title != "" && b.Title != n.Title {
			// Already translated: keep the English, refresh the originals.
			keep(&b.OriginalAuthor, n.Author)
			keep(&b.OriginalDescription, n.Description)
		} else {
			keep(&b.Title, n.Title)
			keep(&b.Author, n.Author)
			keep(&b.Description, n.Description)
			b.OriginalTitle, b.OriginalAuthor, b.OriginalDescription = b.Title, b.Author, b.Description
		}
	} else {
		keep(&b.Title, n.Title)
		keep(&b.Author, n.Author)
		keep(&b.Description, n.Description)
		keep(&b.Status, n.Status)
	}
	keep(&b.CoverURL, n.Cover)
	if n.Language != "" && n.Language != "en" {
		b.Language = n.Language
	}
	if n.FirstChapterURL != "" && (b.FirstChapterURL == "" || n.InputKind != "chapter") {
		b.FirstChapterURL = n.FirstChapterURL
	}
	b.NextID = b.FirstUnusedID()
	return info, nil
}

// mergeList merges the site's chapter list into b's. Chapters are matched
// by link, then by title, never by number, so everything saved about a
// chapter stays with it when the site renumbers.
func mergeList(b *library.Book, n *source.Novel, info *MergeInfo) error {
	old, refs := b.Chapters, n.Chapters
	al := matchChapters(old, refs)

	// Does this list make sense next to the one we know?
	known, found := 0, 0
	for i, c := range old {
		if c.Removed {
			continue
		}
		known++
		if al.match[i] >= 0 {
			found++
		}
	}
	lost := known - found
	switch {
	case known > 0 && len(refs) == 0:
		return &ListError{Site: siteName(b)}
	case known > 0 && found == 0:
		return &ListError{Site: siteName(b), Links: len(refs)*5 >= known*4}
	case lost >= 3 && lost*5 > known:
		if len(refs)*5 >= known*4 {
			return &ListError{Site: siteName(b), Links: true}
		}
		h := listHash(refs)
		if b.Short == nil || b.Short.Hash != h {
			b.Short = &library.ShortList{Hash: h, Seen: time.Now()}
		}
		if time.Since(b.Short.Seen) < shortListWait {
			return &ListError{Site: siteName(b)}
		}
	}
	b.Short = nil
	applyList(b, refs, al, info, true)
	return nil
}

// applyList replaces b's chapters with refs, carrying over everything about
// the chapters al pairs. Saved chapters refs doesn't have stay where they
// were. label marks chapters that are new to the book as New.
func applyList(b *library.Book, refs []source.ChapterRef, al *alignment, info *MergeInfo, label bool) {
	old := b.Chapters
	from := make([]int, len(refs)) // the old chapter behind each ref, or -1
	for j := range from {
		from[j] = -1
	}
	// kept[j+1] are the saved chapters that go after ref j.
	kept := make([][]int, len(refs)+1)
	after := -1
	for i, c := range old {
		if j := al.match[i]; j >= 0 {
			from[j], after = i, j
		} else if c.State == library.StateOK {
			kept[after+1] = append(kept[after+1], i)
		}
	}

	out := make([]library.Chapter, 0, len(refs)+8)
	fresh := []int{} // indexes in out of chapters that need an ID
	num := 0
	keepSaved := func(list []int) {
		for _, i := range list {
			c := old[i]
			id := c.ID()
			num++
			info.Renumbered = info.Renumbered || c.Number != num
			c.Number, c.Removed, c.Wanted = num, true, false
			c.SetID(id)
			out = append(out, c)
		}
	}
	keepSaved(kept[0])
	for j, r := range refs {
		num = max(num+1, r.Number)
		if from[j] < 0 {
			c := library.Chapter{Number: num, Title: r.Title, URL: r.URL, Index: r.Index, Locked: r.Locked}
			if r.Locked {
				c.State = library.StateLocked
			} else {
				c.New = label && len(old) > 0
			}
			fresh = append(fresh, len(out))
			out = append(out, c)
		} else {
			prev := old[from[j]]
			c := prev
			id := prev.ID()
			info.Renumbered = info.Renumbered || prev.Number != num
			c.Number, c.URL, c.Index, c.Locked, c.Removed = num, r.URL, r.Index, r.Locked, false
			c.SetID(id)
			if linkKey(prev.URL) != linkKey(r.URL) {
				c.AltURL = ""
			}
			switch {
			case prev.TitleOriginal != "" && prev.TitleOriginal == r.Title:
				// keep the English title
			case isNumberTitle(r.Title) && !isNumberTitle(prev.Title) && prev.Title != "":
				// a numbered list only knows "Chapter 12"; the page knew more
			default:
				c.Title, c.TitleOriginal = r.Title, ""
			}
			switch {
			case c.State == library.StateOK:
				// saved, whatever the site does with it now
			case r.Locked:
				c.State, c.Wanted, c.Error = library.StateLocked, false, ""
			case prev.Locked:
				c.State, c.Error, c.New = library.StatePending, "", label
				info.Freed = append(info.Freed, id)
			}
			out = append(out, c)
		}
		keepSaved(kept[j+1])
	}

	// IDs are never used twice, so a new chapter can't inherit the files of
	// one that is gone.
	next := b.FirstUnusedID()
	for _, k := range fresh {
		c := &out[k]
		id := max(next, c.Number)
		c.SetID(id)
		next = id + 1
		if len(old) > 0 {
			info.New = append(info.New, id)
			if c.Locked {
				info.NewLocked++
			}
		}
	}
	b.Chapters, b.NextID = out, next
}

// matchChapters pairs the book's chapters with the same site's new list.
func matchChapters(old []library.Chapter, refs []source.ChapterRef) *alignment {
	ot, nt := make([]string, len(old)), make([]string, len(refs))
	for i, c := range old {
		ot[i] = c.Title
		if c.TitleOriginal != "" {
			ot[i] = c.TitleOriginal
		}
	}
	for j, r := range refs {
		nt[j] = r.Title
	}
	al := newAlignment(ot, nt)

	pairBy := func(key func(u string) string) {
		at := map[string]int{}
		for j, r := range refs {
			if k := key(r.URL); k != "" && !al.taken[j] {
				if _, dup := at[k]; dup {
					at[k] = -1
				} else {
					at[k] = j
				}
			}
		}
		for i, c := range old {
			if k := key(c.URL); k != "" && al.match[i] < 0 {
				if j, ok := at[k]; ok && j >= 0 && !al.taken[j] {
					al.pair(i, j)
				}
			}
		}
	}
	pairBy(linkKey)
	pairBy(pathOnly)

	// Some sites give no links, only a position, and one chapter added near
	// the start moves every position after it. There, the titles decide.
	noLinks := false
	for _, r := range refs {
		if r.URL == "" {
			noLinks = true
			break
		}
	}
	if noLinks {
		same := map[int]int{}
		for j, r := range refs {
			same[r.Index] = j
		}
		for i, c := range old {
			if j, ok := same[c.Index]; ok && c.URL == "" && al.match[i] < 0 && !al.taken[j] {
				if k := titleKey(ot[i]); k != "" && k == titleKey(nt[j]) {
					al.pair(i, j)
				}
			}
		}
		al.byTitle(titleKey)
		al.byPosition()
	} else {
		al.byTitle(wordsKey)
	}
	return al
}

var numberTitle = regexp.MustCompile(`(?i)^\s*(chapter|ch\.?)\s*\d+\s*$`)

// isNumberTitle: "Chapter 12" and nothing else.
func isNumberTitle(t string) bool { return numberTitle.MatchString(t) }

func listHash(refs []source.ChapterRef) string {
	h := sha1.New()
	for _, r := range refs {
		fmt.Fprintf(h, "%s|%d|%s\n", linkKey(r.URL), r.Index, r.Title)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// BookRange turns chapter numbers from the site's list (what the add sheet
// shows) into this book's numbers. They differ once the site has removed a
// chapter that is kept here. 0 stays 0 (no limit).
func BookRange(b *library.Book, n *source.Novel, from, to int) (int, int) {
	if n.TOCMode != "list" {
		return from, to
	}
	at := map[string]int{}
	for _, c := range b.Chapters {
		if !c.Removed {
			at[chapterKey(c.URL, c.Index)] = c.Number
		}
	}
	conv := func(num int) int {
		for _, r := range n.Chapters {
			if r.Number == num {
				if m, ok := at[chapterKey(r.URL, r.Index)]; ok {
					return m
				}
			}
		}
		return num
	}
	if from > 0 {
		from = conv(from)
	}
	if to > 0 {
		to = conv(to)
	}
	return from, to
}

func chapterKey(u string, idx int) string {
	if u != "" {
		return u
	}
	return fmt.Sprintf("#%d", idx)
}

// NovelOf rebuilds what reading a chapter needs from a saved book, so a
// download can continue without reading the site's pages again.
func NovelOf(b *library.Book) *source.Novel {
	vars := map[string]string{}
	for k, v := range b.Vars {
		vars[k] = v
	}
	return &source.Novel{SiteID: b.SiteID, SiteName: b.SiteName, URL: b.URL, Title: b.Title, Author: b.Author,
		Language: b.Language, TOCMode: b.TOCMode, FirstChapterURL: b.FirstChapterURL, Vars: vars}
}

// IsListError reports whether err is a refused chapter list.
func IsListError(err error) bool {
	var le *ListError
	return errors.As(err, &le)
}
