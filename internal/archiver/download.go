package archiver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/clean"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// Pick says which chapters to ask for.
type Pick struct {
	From, To int  // numbers, inclusive (0 = no limit)
	Next     int  // only the first Next of them that aren't saved (0 = all)
	Failed   bool // only chapters that failed last time
	Redo     bool // saved chapters too, replacing them
}

// Want marks the chapters p picks as waiting to download, and returns how
// many there are now. Nothing is downloaded until Download runs.
func Want(b *library.Book, p Pick) int {
	n := 0
	for i := range b.Chapters {
		c := &b.Chapters[i]
		if p.From > 0 && c.Number < p.From || p.To > 0 && c.Number > p.To {
			continue
		}
		switch c.State {
		case library.StateLocked:
			continue
		case library.StateGone:
			if !p.Redo {
				continue
			}
		case library.StateOK:
			if !p.Redo || c.Removed {
				continue
			}
		}
		if p.Failed && c.State != library.StateFailed {
			continue
		}
		if p.Next > 0 && n >= p.Next {
			break
		}
		c.Wanted = true
		n++
	}
	if b.TOCMode == "crawl" && !p.Failed {
		// Chapters nobody has seen yet are found by following links.
		last := 0
		if len(b.Chapters) > 0 {
			last = b.Chapters[len(b.Chapters)-1].Number
		}
		switch {
		case p.Next > 0:
			if n < p.Next {
				b.CrawlTo = last + p.Next - n
			}
		case p.To <= 0:
			b.CrawlTo = -1
		case p.To > last:
			b.CrawlTo = p.To
		}
	}
	return n
}

// Unwant forgets every chapter still waiting. Saved chapters stay.
func Unwant(b *library.Book) {
	for i := range b.Chapters {
		b.Chapters[i].Wanted = false
	}
	b.CrawlTo, b.CrawlNew = 0, false
}

// HasWork reports whether Download has anything to do.
func HasWork(b *library.Book) bool { return b.CrawlTo != 0 || b.WantedCount() > 0 }

// ChapterEvent is sent as "chapter" when a chapter's state is recorded.
type ChapterEvent struct {
	Slug   string `json:"slug"`
	ID     int    `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	New    bool   `json:"new,omitempty"`
}

type claimKey struct {
	slug string
	id   int
}

// claim waits until nothing else is downloading a chapter, and keeps it
// that way until the function it returns is called.
func (a *Archiver) claim(ctx context.Context, slug string, id int) (func(), error) {
	k := claimKey{slug, id}
	for {
		a.claimMu.Lock()
		busy, ok := a.claims[k]
		if !ok {
			if a.claims == nil {
				a.claims = map[claimKey]chan struct{}{}
			}
			done := make(chan struct{})
			a.claims[k] = done
			a.claimMu.Unlock()
			return func() {
				a.claimMu.Lock()
				delete(a.claims, k)
				a.claimMu.Unlock()
				close(done)
			}, nil
		}
		a.claimMu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Stops reports an error that isn't about one chapter: the work stops
// and whatever is left stays waiting. It returns the error to report.
func (a *Archiver) Stops(err error) error {
	var check *fetch.CheckError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &check), errors.Is(err, fetch.ErrBlocked), errors.Is(err, fetch.ErrNeedsBrowser),
		errors.Is(err, fetch.ErrNoWindow):
		return err
	case fetch.IsDiskFull(err):
		return fetch.ErrDiskFull
	case errors.Is(err, fetch.ErrOffline):
		return fetch.ErrOffline
	case fetch.MaybeOffline(err) && a.Online != nil && !a.Online():
		return fetch.ErrOffline
	}
	return nil
}

// download is one run of Download.
type download struct {
	a     *Archiver
	slug  string
	novel *source.Novel
	opts  Options
	emit  Emit
	start time.Time

	mu      sync.Mutex
	todo    []int        // chapter IDs, in order
	tried   map[int]bool // chapters this run has finished with
	saved   int
	failed  int
	doing   int
	inline  int // chapters translated as they download (see InlineTranslate)
	stopErr error
}

// Download saves every chapter of a book that is waiting, and for a site
// with no chapter list follows its Next links as far as was asked. Each
// chapter is recorded as soon as it is saved. Chapters that start waiting
// while it runs are downloaded too. When it stops early (cancelled,
// offline, storage full, a human check), the rest stay waiting.
func (a *Archiver) Download(ctx context.Context, slug string, opts Options, emit Emit) error {
	b, err := a.Store.Load(slug)
	if err != nil {
		return err
	}
	emit("started", map[string]any{"slug": b.Slug, "title": b.Title, "stage": "scraping"})
	if b.CoverFile == "" { // a check keeps it up to date after this
		if _, err := a.RefreshCover(ctx, b); err != nil {
			return err
		}
	}
	if err := a.translateWaiting(ctx, b); err != nil {
		return err
	}

	d := &download{a: a, slug: slug, novel: NovelOf(b), opts: opts, emit: emit, start: time.Now(), tried: map[int]bool{}}
	for {
		more, err := d.refill()
		if err != nil {
			return err
		}
		if more {
			if err := d.runWorkers(ctx); err != nil {
				return err
			}
			continue // chapters may have been asked for since
		}
		followed, err := d.follow(ctx)
		if err != nil {
			return err
		}
		if !followed {
			break
		}
	}
	if opts.Result != nil {
		opts.Result.Saved, opts.Result.Failed = d.saved, d.failed
	}
	return ctx.Err()
}

// DownloadChapter saves one chapter now, whatever else is waiting. It's for
// someone waiting to read it. The error is nil when its outcome, good or
// bad, has been recorded.
func (a *Archiver) DownloadChapter(ctx context.Context, slug string, id int, opts Options, emit Emit) error {
	b, err := a.Store.Load(slug)
	if err != nil {
		return err
	}
	d := &download{a: a, slug: slug, novel: NovelOf(b), opts: opts, emit: emit, start: time.Now(), tried: map[int]bool{id: true}, doing: 1}
	d.one(ctx, id)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return d.stopErr
}

// refill reads which chapters are waiting and haven't been tried yet.
func (d *download) refill() (bool, error) {
	b, err := d.a.Store.Load(d.slug)
	if err != nil {
		return false, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.todo = d.todo[:0]
	for _, c := range b.Chapters {
		if c.Wanted && !d.tried[c.ID()] {
			d.todo = append(d.todo, c.ID())
		}
	}
	return len(d.todo) > 0, nil
}

// next takes the next chapter (its ID) to download.
func (d *download) next() (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopErr != nil || len(d.todo) == 0 {
		return 0, false
	}
	id := d.todo[0]
	d.todo = d.todo[1:]
	d.tried[id] = true
	d.doing++
	return id, true
}

func (d *download) stop(err error) {
	d.mu.Lock()
	if d.stopErr == nil {
		d.stopErr = err
	}
	d.mu.Unlock()
}

func (d *download) runWorkers(ctx context.Context) error {
	var wg sync.WaitGroup
	for w := 0; w < workerCount(d.opts.Concurrency); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if d.opts.Gate != nil {
					if err := d.opts.Gate(ctx); err != nil {
						d.stop(err)
						return
					}
				}
				if ctx.Err() != nil {
					return
				}
				id, ok := d.next()
				if !ok {
					return
				}
				d.one(ctx, id)
			}
		}()
	}
	wg.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return d.stopErr
}

// one downloads a chapter and records how it went, unless it stopped
// waiting since it was listed (deleted, cancelled, or downloaded already).
func (d *download) one(ctx context.Context, id int) {
	doing := true
	finished := func() {
		if doing {
			doing = false
			d.mu.Lock()
			d.doing--
			d.mu.Unlock()
		}
	}
	defer finished()
	release, err := d.a.claim(ctx, d.slug, id)
	if err != nil {
		return
	}
	defer release()
	b, err := d.a.Store.Load(d.slug)
	if err != nil {
		d.stop(err)
		return
	}
	c := b.ByID(id)
	if c == nil || !c.Wanted {
		return
	}
	got := d.a.downloadOne(ctx, b, d.novel, *c, d.opts)
	finished()
	if got.state != library.StateOK {
		if ctx.Err() != nil {
			return // stays waiting
		}
		if err := d.a.Stops(got.err); err != nil {
			d.stop(err)
			return
		}
	}
	if err := d.record(ctx, id, got); err != nil {
		if full := d.a.Stops(err); full != nil {
			err = full
		}
		d.stop(err)
	}
}

// record saves the outcome of one chapter straight away, and reports it.
func (d *download) record(ctx context.Context, id int, got outcome) error {
	var ev ChapterEvent
	waiting := 0
	b, err := d.a.Store.Update(d.slug, func(b *library.Book) error {
		c := b.ByID(id)
		if c == nil {
			return fmt.Errorf("that chapter isn't in the book any more")
		}
		was := c.State
		c.Wanted = false
		if got.state != library.StateOK && was == library.StateOK {
			// A fresh copy of a saved chapter didn't work out: keep ours.
			c.Error = ""
		} else {
			c.State, c.Words, c.Error = got.state, got.words, got.message
		}
		if got.alt != "" {
			c.AltURL = got.alt
		}
		if got.title != "" && (c.Title == "" || isNumberTitle(c.Title)) {
			c.Title = got.title // sequential TOCs only know "Chapter N"
		}
		if was == library.StateLocked && got.state == library.StateOK {
			// This site doesn't say which chapters are paid, so one turning
			// free is the only sign the next one may be too.
			unlockNext(b, id)
		}
		ev = ChapterEvent{Slug: d.slug, ID: id, Number: c.Number, Title: c.Title, State: c.State, Error: c.Error, New: c.New}
		waiting = b.WantedCount()
		return nil
	})
	if err != nil {
		return err
	}
	if got.state == library.StateOK {
		d.translateInline(ctx, b, id)
	}

	d.mu.Lock()
	switch got.state {
	case library.StateOK:
		d.saved++
	case library.StateFailed:
		d.failed++
	}
	p := d.progress(len(d.tried)-d.doing, waiting)
	p.Scraped, p.Failed = d.saved, d.failed
	d.mu.Unlock()
	p.ChapterNum, p.ChapterTitle, p.Slug, p.Title = ev.Number, ev.Title, b.Slug, b.Title
	p.Status = map[string]string{library.StateOK: "ok", library.StateGone: "gone"}[got.state]
	if p.Status == "" {
		p.Status = "err"
	}
	d.emit("chapter", ev)
	d.emit("progress", p)
	return nil
}

// progress describes the run after done chapters with waiting left (those
// being downloaded now count as waiting). Callers hold d.mu.
func (d *download) progress(done, waiting int) Progress {
	total := done + waiting
	speed := float64(done) / math.Max(time.Since(d.start).Seconds(), 0.1)
	eta := time.Duration(float64(waiting)/math.Max(speed, 0.01)) * time.Second
	return Progress{Stage: "scraping", Current: done, Total: total,
		Speed: fmt.Sprintf("%.1f ch/s", speed), Eta: eta.Round(time.Second).String(),
		Percentage: int(math.Round(float64(done) / math.Max(float64(total), 1) * 100))}
}

// unlockNext asks for the next chapter that turned out to be paid when it
// was tried, after the one with this ID.
func unlockNext(b *library.Book, id int) {
	past := false
	for i := range b.Chapters {
		c := &b.Chapters[i]
		if past && c.State == library.StateLocked && !c.Locked {
			c.Wanted = true
			return
		}
		past = past || c.ID() == id
	}
}

func (d *download) translateInline(ctx context.Context, b *library.Book, id int) {
	if !d.a.shouldTranslate(b) {
		return
	}
	d.mu.Lock()
	ok := d.inline < InlineTranslate
	if ok {
		d.inline++
	}
	d.mu.Unlock()
	if ok {
		_ = d.a.translateID(ctx, b, id)
	}
}

func workerCount(n int) int {
	if n <= 0 {
		return 4
	}
	return min(n, 8)
}

// outcome is how downloading one chapter went. err is set unless it was
// saved.
type outcome struct {
	state   string
	words   int
	title   string
	alt     string // where the chapter really is (numbered lists)
	message string // what went wrong, for the chapter list
	err     error
}

func failedWith(state string, err error) outcome {
	return outcome{state: state, message: err.Error(), err: err}
}

func (a *Archiver) downloadOne(ctx context.Context, b *library.Book, novel *source.Novel, c library.Chapter, opts Options) outcome {
	ref := source.ChapterRef{Number: c.Number, Title: c.Title, URL: c.URL, Index: c.Index}
	if c.AltURL != "" {
		ref.URL = c.AltURL
	}
	first := ref.URL
	alt := ""
	ch, err := a.Engine.FetchChapter(ctx, novel, ref)
	if err != nil && isNotFound(err) && a.Engine.NumberedTOC(novel.SiteID) {
		// The URL was a guess from the chapter number. Ask the chapter
		// before it where its Next link really goes.
		next, gone := a.realNext(ctx, b, novel, c)
		switch {
		case gone:
			return failedWith(library.StateGone, fmt.Errorf("%s has no chapter %d; the chapter before it links straight past it.", siteName(b), c.Number))
		case next != "" && next != first:
			ref.URL = next
			if ch, err = a.Engine.FetchChapter(ctx, novel, ref); err == nil {
				alt = next
			}
		}
	}
	if err != nil {
		if errors.Is(err, source.ErrLocked) {
			return failedWith(library.StateLocked, err)
		}
		return failedWith(library.StateFailed, err)
	}
	if c.State == library.StateOK {
		if old, err := a.Store.ReadChapterID(b.Slug, c.ID()); err == nil && worse(old, ch) {
			return failedWith(library.StateFailed, errWorse)
		}
	}
	words, err := a.saveChapter(ctx, b, c.ID(), ch, opts)
	if err != nil {
		return failedWith(library.StateFailed, err)
	}
	return outcome{state: library.StateOK, words: words, title: ch.Title, alt: alt}
}

// errWorse: the site's copy looks incomplete next to the saved one.
var errWorse = errors.New("the site’s version looks incomplete, so your copy was kept")

// worse reports whether the site's copy of a chapter can't be trusted to
// replace the saved one: it is empty, or less than half as long (a login
// page, a teaser, a half-loaded page).
func worse(saved string, ch *source.Chapter) bool {
	have := len([]rune(TextOf(saved)))
	got := len([]rune(TextOf(fragment(ch, clean.Chapter(ch.HTML, ch.Title, ch.BaseURL).HTML))))
	return have > 0 && got*2 < have
}

// fragment is a chapter as it's stored: its title, then its text.
func fragment(ch *source.Chapter, html string) string {
	return "<h1 class=\"ch-title\">" + htmlEscape(ch.Title) + "</h1>\n" + html
}

// saveChapter cleans a chapter, downloads its images (rewriting their links
// to local files) and stores it under the chapter's ID.
func (a *Archiver) saveChapter(ctx context.Context, b *library.Book, id int, ch *source.Chapter, opts Options) (int, error) {
	res := clean.Chapter(ch.HTML, ch.Title, ch.BaseURL)
	html := res.HTML
	if !opts.SkipImages {
		for _, u := range res.ImageURLs {
			local, err := a.saveImage(ctx, b, u)
			if fetch.IsDiskFull(err) {
				return 0, err
			}
			if err != nil {
				continue // keep remote URL; text still works offline
			}
			html = strings.ReplaceAll(html, `src="`+htmlAttrEscape(u)+`"`, `src="img/`+local+`"`)
		}
	}
	if ctx.Err() != nil {
		return 0, ctx.Err() // images may be missing: do it again next time
	}
	return res.Words, a.Store.WriteChapterID(b.Slug, id, fragment(ch, html))
}
