// Package archiver runs download jobs: discover → merge with the stored
// book → download chapters (with images) → save, reporting progress.
package archiver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
	"novelarchiver/internal/translate"
)

// Emit sends a UI event ("started", "status", "progress", "done", "error").
type Emit func(event string, data any)

// Options for one job.
type Options struct {
	Concurrency int // parallel chapter downloads (capped by per-host limit)
	SkipImages  bool
	// Gate, when set, is called before each chapter. It may block (it's
	// another job's turn, waiting for Wi-Fi) and returns an error to stop.
	Gate func(ctx context.Context) error
	// Result, when set, receives what the job changed.
	Result *Result
}

// Result reports what a download did.
type Result struct {
	Saved      int
	Failed     int
	Found      []int // IDs of new chapters found by following links
	NextLocked bool  // following links stopped at a paid chapter
}

// Progress matches the event shape the frontend already understands.
type Progress struct {
	Stage        string `json:"stage"`
	Current      int    `json:"current"`
	Total        int    `json:"total"`
	Scraped      int    `json:"scraped"`
	Cached       int    `json:"cached"`
	Failed       int    `json:"failed"`
	Speed        string `json:"speed"`
	Eta          string `json:"eta"`
	Percentage   int    `json:"percentage"`
	ChapterNum   int    `json:"chapterNum,omitempty"`
	ChapterTitle string `json:"chapterTitle,omitempty"`
	Status       string `json:"status,omitempty"`
	Message      string `json:"message,omitempty"`
	Slug         string `json:"slug,omitempty"`
	Title        string `json:"title,omitempty"`
}

// Archiver ties the engine to the library.
type Archiver struct {
	Engine *source.Engine
	Store  *library.Store
	Files  fetch.Fetcher // used for covers and images
	// Translator puts chapters of Chinese, Japanese and Korean novels into
	// English as they download (nil: no translation).
	Translator translate.Translator
	// Online says whether the internet can be reached. It is asked when a
	// request fails in a way that could mean it can't (nil: assume it can).
	Online func() bool

	createMu sync.Mutex // one new book at a time, so a link can't be added twice
	claimMu  sync.Mutex
	claims   map[claimKey]chan struct{} // chapters being downloaded now
}

// Fetch adds a discovered novel to the library (or updates it there) and
// downloads the chapters pick asks for.
func (a *Archiver) Fetch(ctx context.Context, n *source.Novel, pick Pick, opts Options, emit Emit) error {
	b, _, err := a.Merge("", n, func(b *library.Book, _ *MergeInfo) {
		pick.From, pick.To = BookRange(b, n, pick.From, pick.To)
		Want(b, pick)
	})
	if err != nil {
		return err
	}
	if err := a.Download(ctx, b.Slug, opts, emit); err != nil {
		return err
	}
	if b, err = a.Store.Load(b.Slug); err != nil {
		return err
	}
	ok, failed, locked, _ := b.Counts()
	emit("done", map[string]any{
		"slug": b.Slug, "title": b.Title, "catalogUrl": "/library/" + b.Slug + "/",
		"ok": ok, "failed": failed, "locked": locked,
	})
	return nil
}

// realNext reads the Next link of the nearest chapter before c that the
// site has. It returns that link, or gone=true when the link skips c (it
// goes to a later chapter's address, or there is no Next at all and c is
// past the end).
func (a *Archiver) realNext(ctx context.Context, b *library.Book, novel *source.Novel, c library.Chapter) (next string, gone bool) {
	var prev *library.Chapter
	later := map[string]bool{}
	for i := range b.Chapters {
		x := &b.Chapters[i]
		switch {
		case x.Number < c.Number && x.State != library.StateGone && (prev == nil || x.Number > prev.Number):
			prev = x
		case x.Number > c.Number:
			later[strings.TrimRight(x.URL, "/")] = true
			if x.AltURL != "" {
				later[strings.TrimRight(x.AltURL, "/")] = true
			}
		}
	}
	if prev == nil {
		return "", false
	}
	pu := prev.URL
	if prev.AltURL != "" {
		pu = prev.AltURL
	}
	pch, err := a.Engine.FetchChapter(ctx, novel, source.ChapterRef{Number: prev.Number, URL: pu, Index: prev.Index})
	if err != nil {
		return "", false // can't tell; stays failed
	}
	next = strings.TrimRight(pch.NextURL, "/")
	if next == "" {
		return "", len(later) == 0
	}
	if later[next] {
		return "", true
	}
	return next, false
}

func isNotFound(err error) bool {
	var he *fetch.HTTPError
	return errors.As(err, &he) && (he.Status == 404 || he.Status == 410)
}

func siteName(b *library.Book) string {
	if b.SiteName != "" {
		return b.SiteName
	}
	return "The site"
}

// GetFile downloads a cover or image: plain HTTP first, then the site
// browser when the site refuses plain requests (e.g. behind Cloudflare).
func (a *Archiver) GetFile(ctx context.Context, u, referer string) (*fetch.Page, error) {
	var lastErr error
	if a.Files != nil {
		page, err := a.Files.Get(ctx, u, referer)
		if err == nil && looksLikeImage(page) {
			return page, nil
		}
		lastErr = err
	}
	if a.Engine != nil && a.Engine.Browser != nil {
		page, err := a.Engine.Browser.Get(ctx, u, referer)
		if err == nil && looksLikeImage(page) {
			return page, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no image at %s", u)
	}
	return nil, lastErr
}

// looksLikeImage rejects HTML error/challenge pages served instead of an image.
func looksLikeImage(p *fetch.Page) bool {
	if p == nil || len(p.Body) < 64 {
		return false
	}
	ct := strings.ToLower(p.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "image/") {
		return true
	}
	head := strings.ToLower(string(p.Body[:min(len(p.Body), 256)]))
	return !strings.Contains(head, "<html") && !strings.Contains(head, "<!doctype")
}

func (a *Archiver) saveImage(ctx context.Context, b *library.Book, u string) (string, error) {
	page, err := a.GetFile(ctx, u, b.URL)
	if err != nil {
		return "", err
	}
	name := library.ImageName(u, page.Header.Get("Content-Type"))
	return name, a.Store.WriteFile(b.Slug, "img/"+name, page.Body)
}

// RefreshCover downloads the site's poster. The saved one is replaced only
// when the new download worked and differs; it reports whether it changed.
// The only error is a full disk.
func (a *Archiver) RefreshCover(ctx context.Context, b *library.Book) (bool, error) {
	if b.CoverURL == "" {
		return false, nil
	}
	page, err := a.GetFile(ctx, b.CoverURL, b.URL)
	if err != nil || len(page.Body) < 200 {
		return false, nil
	}
	if b.CoverFile != "" {
		if p, err := a.Store.FilePath(b.Slug, b.CoverFile); err == nil {
			if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, page.Body) {
				return false, nil
			}
		}
	}
	name := "cover" + path.Ext(library.ImageName(b.CoverURL, page.Header.Get("Content-Type")))
	old := ""
	if err = a.Store.WriteFile(b.Slug, name, page.Body); err == nil {
		_, err = a.Store.Update(b.Slug, func(nb *library.Book) error {
			old, nb.CoverFile = nb.CoverFile, name
			return nil
		})
	}
	if err != nil {
		if fetch.IsDiskFull(err) {
			return false, fetch.ErrDiskFull
		}
		return false, nil
	}
	if old != "" && old != name {
		if p, err := a.Store.FilePath(b.Slug, old); err == nil {
			_ = os.Remove(p)
		}
	}
	b.CoverFile = name
	return true, nil
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;").Replace(s)
}

// htmlAttrEscape mirrors how bluemonday serialises '&' in attribute values.
func htmlAttrEscape(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }

// TextOf reduces a fragment to its visible words, so image paths (local
// vs remote) and markup details don't count as a revision.
func TextOf(html string) string {
	var out strings.Builder
	in := false
	for _, r := range html {
		switch {
		case r == '<':
			in = true
			out.WriteByte(' ')
		case r == '>':
			in = false
		case !in:
			out.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
