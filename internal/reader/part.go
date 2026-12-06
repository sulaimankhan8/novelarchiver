package reader

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"novelarchiver/internal/library"
)

// The in-app reader gets a chapter as data, so opening one never loads a
// new page.
//
//	/library/{slug}/{n}?part=read       the chapter, and what's around it
//	    &open=1                         it's being read: make it your place
//	    &text=original                  not the English copy
//	/library/{slug}/{n}?part=translate  translate it now

// nearby is a chapter before or after the one being read.
type nearby struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	State   string `json:"state"`
	URL     string `json:"url"`
	Waiting bool   `json:"waiting,omitempty"`
}

// chapterData is what the in-app reader shows.
type chapterData struct {
	Slug   string `json:"slug"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Book   string `json:"book"`
	Site   string `json:"site"`
	Status string `json:"status"`
	Total  int    `json:"total"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	Read   bool   `json:"read"`

	// Saved is whether there's text to show, in HTML.
	Saved bool   `json:"saved"`
	HTML  string `json:"html"`

	// For a book in another language: what HTML is in, whether there's an
	// English copy, whether to translate it now, and how many minutes
	// Google has asked the app to wait.
	Foreign   bool   `json:"foreign"`
	Lang      string `json:"lang"`
	English   bool   `json:"english"`
	Translate bool   `json:"translate"`
	PausedMin int    `json:"pausedMin"`

	// Prev and Next are the chapters either side, past any numbers the
	// site doesn't have. Gap is the first such number before Next, and
	// Skip the chapter to go to instead when Next is paid.
	Prev int     `json:"prev"`
	Next *nearby `json:"next"`
	Gap  int     `json:"gap,omitempty"`
	Skip int     `json:"skip,omitempty"`
	// NoList is set when the site has no chapter list, so there may be
	// more chapters than these.
	NoList bool `json:"noList"`

	// Place is where you are in this chapter, and Back the chapter you
	// left by jumping here.
	Place  library.Place `json:"place"`
	Back   int           `json:"back,omitempty"`
	Listen bool          `json:"listen"`
}

const missingFile = "its file is missing or damaged"

// readPart returns a chapter for the in-app reader.
func (h *Handler) readPart(w http.ResponseWriter, r *http.Request, b *library.Book, n int) {
	q := r.URL.Query()
	c := b.ByNumber(n)
	if c == nil {
		http.Error(w, "No such chapter.", http.StatusNotFound)
		return
	}
	body, err := h.Store.ReadChapter(b.Slug, n)
	saved := err == nil && strings.TrimSpace(body) != ""
	if c.State == library.StateOK && !saved && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		// Say so, and let it be downloaded again. A file that can't be
		// opened just now (in use by a backup, say) isn't damaged.
		id := c.ID()
		if nb, err := h.Store.Update(b.Slug, func(b *library.Book) error {
			for i := range b.Chapters {
				if c := &b.Chapters[i]; c.ID() == id && c.State == library.StateOK {
					c.State, c.Error = library.StateFailed, missingFile
				}
			}
			return nil
		}); err == nil {
			b = nb
			if c = b.ByNumber(n); c == nil {
				http.Error(w, "No such chapter.", http.StatusNotFound)
				return
			}
		}
	}
	if saved && q.Get("open") == "1" {
		if err := h.Store.SetReading(b.Slug, n); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	rd := h.Store.Reading(b.Slug)
	d := chapterData{
		Slug: b.Slug, Number: n, Title: c.Title, Book: b.Title, Site: b.SiteName, Status: b.Status,
		Total: len(b.Chapters), URL: c.URL, State: c.State, Error: c.Error, Read: rd.HasRead(c.ID()),
		Saved: saved, Foreign: b.Foreign(), Lang: "en", NoList: b.TOCMode == "crawl",
	}
	if saved {
		d.HTML = body
	}
	if d.Foreign {
		d.Lang = b.Language
		if en, err := h.Store.ReadTranslation(b.Slug, n); err == nil && saved {
			d.English = true
			if q.Get("text") != "original" {
				d.HTML, d.Lang = en, "en"
			}
		}
		if saved && !d.English && h.Translate != nil && b.Translating() {
			d.Translate = true
			if h.Paused != nil {
				d.PausedMin = int((h.Paused() + time.Minute - 1) / time.Minute)
			}
		}
	}
	d.Listen = h.Listen != nil && saved && (!d.Foreign || d.English)
	d.around(b, n)
	if rd.Chapter == n {
		d.Place = rd.Place
	}
	if rd.Back != nil {
		d.Back = rd.Back.Chapter
	}
	writeJSON(w, d)
}

// around fills in the chapters before and after chapter n.
func (d *chapterData) around(b *library.Book, n int) {
	after := false
	for _, c := range b.Chapters {
		switch {
		case c.Number == n:
			after = true
		case c.State == library.StateGone:
			if after && d.Next == nil && d.Gap == 0 {
				d.Gap = c.Number
			}
		case !after:
			d.Prev = c.Number
		case d.Next == nil:
			d.Next = &nearby{c.Number, c.Title, c.State, c.URL, c.Wanted}
			if c.State == library.StateOK || !c.Locked && c.State != library.StateLocked {
				return
			}
			d.Next.State = library.StateLocked
		case c.State == library.StateOK || !c.Locked && c.State != library.StateLocked:
			d.Skip = c.Number
			return
		}
	}
}

// translatePart translates a chapter, and returns once it's done.
func (h *Handler) translatePart(w http.ResponseWriter, r *http.Request, b *library.Book, n int) {
	if h.Translate == nil || !b.Foreign() {
		http.Error(w, "This book isn't translated.", http.StatusBadRequest)
		return
	}
	out := map[string]any{"ok": true}
	if err := h.Translate(r.Context(), b.Slug, n); err != nil {
		out = map[string]any{"ok": false, "error": err.Error()}
		if h.Paused != nil {
			out["pausedMin"] = int((h.Paused() + time.Minute - 1) / time.Minute)
		}
	}
	writeJSON(w, out)
}
