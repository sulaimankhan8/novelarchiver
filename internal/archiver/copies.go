package archiver

import (
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// Copies is how another copy of a book was merged into one (a restore).
type Copies struct {
	// IDs turns a chapter's ID in the other copy into its ID in this one.
	IDs map[int]int
	// Files are the chapters (IDs in the other copy) whose text this one
	// was missing. It now counts them as saved, so their files have to be
	// put in place.
	Files []int
	// Renumbered: chapters this copy had have other numbers now.
	Renumbered bool
}

// MergeCopy adds what another copy of the same book (from the same site)
// has and b doesn't. Nothing b has is replaced, and nothing becomes waiting
// to download. have reports whether the other copy really has a chapter's
// file.
func MergeCopy(b, other *library.Book, have func(id int) bool) Copies {
	refs := make([]source.ChapterRef, len(other.Chapters))
	for j, c := range other.Chapters {
		t := c.Title
		if c.TitleOriginal != "" {
			t = c.TitleOriginal
		}
		refs[j] = source.ChapterRef{Number: c.Number, Title: t, URL: c.URL, Index: c.Index}
	}
	al := matchChapters(b.Chapters, refs)
	mine := map[int]int{} // index in other -> index in b
	for i, j := range al.match {
		if j >= 0 {
			mine[j] = i
		}
	}

	out := Copies{IDs: map[int]int{}}
	next := b.FirstUnusedID()
	// added[i+1] are the chapters only the other copy has that go after b's
	// chapter i.
	added := make([][]library.Chapter, len(b.Chapters)+1)
	after := -1
	for j, c := range other.Chapters {
		saved := c.State == library.StateOK && have(c.ID())
		if i, ok := mine[j]; ok {
			after = i
			m := &b.Chapters[i]
			out.IDs[c.ID()] = m.ID()
			if saved && m.State != library.StateOK {
				m.State, m.Words, m.Error, m.Wanted = library.StateOK, c.Words, "", false
				m.Translated, m.TranslateError, m.Revised = c.Translated, "", c.Revised
				out.Files = append(out.Files, c.ID())
			}
			continue
		}
		if b.TOCMode == "crawl" && !saved {
			continue // following links finds it again
		}
		id := c.ID()
		c.Wanted, c.New = false, false
		if !saved && c.State == library.StateOK {
			c.State, c.Words = library.StatePending, 0
		}
		if saved {
			out.Files = append(out.Files, id)
		}
		out.IDs[id] = next
		c.File = next // Number is set below
		next++
		added[after+1] = append(added[after+1], c)
	}

	list := make([]library.Chapter, 0, len(b.Chapters)+len(other.Chapters))
	num := 0
	put := func(c library.Chapter, known bool) {
		id := c.ID()
		n := num + 1
		if known {
			n = max(n, c.Number)
			out.Renumbered = out.Renumbered || n != c.Number
		}
		num = n
		c.Number = n
		c.SetID(id)
		list = append(list, c)
	}
	for _, c := range added[0] {
		put(c, false)
	}
	for i, c := range b.Chapters {
		put(c, true)
		for _, a := range added[i+1] {
			put(a, false)
		}
	}
	b.Chapters, b.NextID = list, next
	if b.TOCMode == "crawl" && len(added[len(added)-1]) > 0 {
		b.NextURL = other.NextURL // the last chapter came from the other copy
	}
	return out
}
