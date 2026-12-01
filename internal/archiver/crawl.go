package archiver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// Some sites have no chapter list the app can read. Their chapters are
// found by following each one's Next link. Book.NextURL is the link after
// the last chapter found.

// knownLink reports whether a Next link goes somewhere the book already
// has: back to a chapter, or to the novel's own page (which is where some
// sites point it when there is nothing after the last chapter).
func knownLink(b *library.Book, u string) bool {
	k := linkKey(u)
	if k == linkKey(b.URL) {
		return true
	}
	for _, c := range b.Chapters {
		if k == linkKey(c.URL) || c.AltURL != "" && k == linkKey(c.AltURL) {
			return true
		}
	}
	return false
}

func lastChapter(b *library.Book) (library.Chapter, bool) {
	for i := len(b.Chapters) - 1; i >= 0; i-- {
		if c := b.Chapters[i]; !c.Removed && c.URL != "" {
			return c, true
		}
	}
	return library.Chapter{}, false
}

// lookAhead finds the link after the last chapter. When none is known it
// opens the last chapter again, because a chapter that came out since is
// only linked from there. "" means there's nothing new.
func (a *Archiver) lookAhead(ctx context.Context, b *library.Book, novel *source.Novel) (string, error) {
	if b.NextURL != "" && !knownLink(b, b.NextURL) {
		return b.NextURL, nil
	}
	last, ok := lastChapter(b)
	if !ok {
		return b.FirstChapterURL, nil
	}
	u := last.URL
	if last.AltURL != "" {
		u = last.AltURL
	}
	ch, err := a.Engine.FetchChapter(ctx, novel, source.ChapterRef{Number: last.Number, Title: last.Title, URL: u, Index: last.Index})
	if err != nil {
		return "", err
	}
	if ch.NextURL == "" || knownLink(b, ch.NextURL) {
		return "", nil
	}
	return ch.NextURL, nil
}

// endsHere reports whether an error on the page after the last chapter
// means there is no such chapter (yet).
func endsHere(err error) bool { return isNotFound(err) || errors.Is(err, source.ErrNoContent) }

// CrawlCheck is what CheckNext found.
type CrawlCheck struct {
	More   bool // there's at least one more chapter
	Locked bool // ...and the next one is paid
}

// CheckNext looks for a chapter after the last one, for a site with no
// chapter list. It opens at most two pages and saves no chapter, only the
// link to the next one.
func (a *Archiver) CheckNext(ctx context.Context, slug string) (CrawlCheck, error) {
	b, err := a.Store.Load(slug)
	if err != nil {
		return CrawlCheck{}, err
	}
	novel := NovelOf(b)
	next, err := a.lookAhead(ctx, b, novel)
	if err != nil {
		return CrawlCheck{}, err
	}
	res := CrawlCheck{More: next != ""}
	if next != "" {
		_, err := a.Engine.FetchChapter(ctx, novel, source.ChapterRef{Number: len(b.Chapters) + 1, URL: next})
		switch {
		case errors.Is(err, source.ErrLocked):
			res.Locked = true
		case err != nil && endsHere(err):
			next, res.More = "", false
		case err != nil:
			return CrawlCheck{}, err
		}
	}
	_, err = a.Store.Update(slug, func(b *library.Book) error {
		b.NextURL = next
		return nil
	})
	return res, err
}

// KeepFollowing asks for what CheckNext found, when the book is keeping up.
// (It returns an error only to suit Store.Update.)
func KeepFollowing(b *library.Book, found CrawlCheck) error {
	if found.More && b.KeepUp && b.CrawlTo == 0 {
		// Everything after the chapters there are now is new, unless none
		// were saved yet.
		b.CrawlTo, b.CrawlNew = -1, len(b.Chapters) > 0
	}
	return nil
}

// follow downloads one chapter by its Next link, if the book was asked to
// go further. It reports false when there's nothing left to follow.
func (d *download) follow(ctx context.Context) (bool, error) {
	a := d.a
	b, err := a.Store.Load(d.slug)
	if err != nil || b.CrawlTo == 0 {
		return false, err
	}
	num := 1
	if len(b.Chapters) > 0 {
		num = b.Chapters[len(b.Chapters)-1].Number + 1
	}
	finish := func(next string) error {
		_, err := a.Store.Update(d.slug, func(b *library.Book) error {
			b.NextURL, b.CrawlTo, b.CrawlNew = next, 0, false
			return nil
		})
		return err
	}
	if b.CrawlTo > 0 && num > b.CrawlTo {
		return false, finish(b.NextURL)
	}
	if d.opts.Gate != nil {
		if err := d.opts.Gate(ctx); err != nil {
			return false, err
		}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	problem := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if stop := a.Stops(err); stop != nil {
			return stop
		}
		return fmt.Errorf("chapter %d: %w", num, err)
	}
	next, err := a.lookAhead(ctx, b, d.novel)
	if err != nil {
		return false, problem(err)
	}
	if next == "" {
		return false, finish("")
	}
	ch, err := a.Engine.FetchChapter(ctx, d.novel, source.ChapterRef{Number: num, Title: fmt.Sprintf("Chapter %d", num), URL: next})
	switch {
	case errors.Is(err, source.ErrLocked):
		// Keep the link: it may be free the next time it's checked.
		d.emit("status", map[string]any{"slug": d.slug, "message": fmt.Sprintf("Stopped at chapter %d: it's paid on %s.", num, b.SiteName)})
		if d.opts.Result != nil {
			d.opts.Result.NextLocked = true
		}
		return false, finish(next)
	case err != nil && endsHere(err) && len(b.Chapters) > 0:
		return false, finish("")
	case err != nil:
		return false, problem(err)
	}

	id := b.FirstUnusedID()
	words, err := a.saveChapter(ctx, b, id, ch, d.opts)
	if err != nil {
		return false, problem(err)
	}
	var ev ChapterEvent
	b, err = a.Store.Update(d.slug, func(b *library.Book) error {
		c := library.Chapter{Number: num, Title: ch.Title, URL: next, State: library.StateOK, Words: words, New: b.CrawlNew}
		c.SetID(id)
		b.Chapters = append(b.Chapters, c)
		b.NextID = id + 1
		b.NextURL = ""
		if ch.NextURL != "" && !knownLink(b, ch.NextURL) {
			b.NextURL = ch.NextURL
		}
		ev = ChapterEvent{Slug: d.slug, ID: id, Number: num, Title: c.Title, State: c.State, New: c.New}
		return nil
	})
	if err != nil {
		return false, problem(err)
	}
	if b.NextURL == "" {
		// The page we just read had no next link: this is the latest.
		if err := finish(""); err != nil {
			return false, problem(err)
		}
	}
	d.translateInline(ctx, b, id)
	d.mu.Lock()
	d.saved++
	d.tried[id] = true
	p := Progress{Stage: "scraping", Current: num, Total: max(num, b.CrawlTo), Scraped: d.saved, Failed: d.failed,
		Speed: fmt.Sprintf("%.1f ch/s", float64(d.saved)/max(time.Since(d.start).Seconds(), 0.1)), Eta: "following links…",
		Percentage: crawlPercent(num, b.CrawlTo), ChapterNum: num, ChapterTitle: ev.Title, Status: "ok", Slug: b.Slug, Title: b.Title}
	d.mu.Unlock()
	if d.opts.Result != nil && ev.New {
		d.opts.Result.Found = append(d.opts.Result.Found, id)
	}
	d.emit("chapter", ev)
	d.emit("progress", p)
	return b.NextURL != "", nil
}

func crawlPercent(n, limit int) int {
	if limit <= 0 {
		return 50
	}
	return min(100, n*100/limit)
}
