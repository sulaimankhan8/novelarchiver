package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// ---- downloads

// ScrapeOptions come from the download form.
type ScrapeOptions struct {
	URL          string `json:"url"`
	StartChapter int    `json:"startChapter"`
	EndChapter   int    `json:"endChapter"`
	Concurrency  int    `json:"concurrency"`
	Force        bool   `json:"force"`
	SkipImages   bool   `json:"skipImages"`
	// FromPasted: when a chapter link was pasted, start from that chapter.
	FromPasted bool `json:"fromPasted"`
	// KeepUp says whether new chapters are downloaded when they're found.
	// Left out, it is on unless only part of the novel was asked for.
	KeepUp *bool `json:"keepUp,omitempty"`
}

// StartScrape adds a novel to the library (or more of one that's there) and
// queues its download.
func (a *Service) StartScrape(opts ScrapeOptions) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	link := strings.TrimSpace(opts.URL)
	if link == "" {
		return nil, errors.New("paste a novel or chapter link first")
	}
	args := downloadArgs{SkipImages: opts.SkipImages, Concurrency: opts.Concurrency, Add: &addArgs{
		From: opts.StartChapter, To: opts.EndChapter, FromPasted: opts.FromPasted, Force: opts.Force, KeepUp: opts.KeepUp}}
	a.mu.Lock()
	d, ok := a.lastDisc[link]
	a.mu.Unlock()
	if ok {
		// It was just previewed: it's in the library straight away.
		b, err := a.addNovel(d.novel, *args.Add)
		if err != nil {
			return nil, friendly(err)
		}
		args.Add = nil
		a.emitRaw("library", map[string]any{"slug": b.Slug})
		r := added(a.addDownload(b, args, true))
		r["slug"] = b.Slug
		return r, nil
	}
	return added(a.jobs.Add(withArgs(jobs.Job{Media: Novel, Kind: jobs.Download, URL: link, Title: link}, args), true)), nil
}

// addNovel puts a discovered novel in the library and asks for chapters.
func (a *Service) addNovel(n *source.Novel, add addArgs) (*library.Book, error) {
	b, _, err := a.arch.Merge("", n, func(b *library.Book, info *archiver.MergeInfo) {
		from, to := add.From, add.To
		if add.FromPasted && n.InputChapter > 0 && from == 0 {
			from = n.InputChapter
		}
		from, to = archiver.BookRange(b, n, from, to)
		archiver.Want(b, archiver.Pick{From: from, To: to, Redo: add.Force})
		switch {
		case add.KeepUp != nil:
			b.KeepUp = *add.KeepUp
		case info.Created:
			b.KeepUp = to == 0 && a.GetSettings().KeepUpNew
		}
	})
	return b, err
}

func (a *Service) runDownload(ctx context.Context, h *jobs.Handle) (any, error) {
	j := h.Job()
	var args downloadArgs
	if err := j.Into(&args); err != nil {
		return nil, err
	}
	if args.Add != nil {
		h.Set(func(j *jobs.Job) { j.Message = "Reading the novel's page…" })
		n, err := a.discoverFresh(ctx, j.URL, func(m string) { h.Set(func(j *jobs.Job) { j.Message = m }) })
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b, err := a.addNovel(n, *args.Add)
		if err != nil {
			return nil, err
		}
		args.Add = nil
		h.Keep(func(j *jobs.Job) {
			j.Slug, j.Title, j.Site, j.Cover = b.Slug, b.Title, b.SiteID, a.coverPath(b)
			j.Args = jobs.Encode(args)
		})
		j = h.Job()
		a.emitRaw("library", map[string]any{"slug": b.Slug})
	}

	start := time.Now()
	var res archiver.Result
	err := a.arch.Download(ctx, j.Slug, archiver.Options{
		Concurrency: args.Concurrency, SkipImages: args.SkipImages, Gate: h.Gate, Result: &res,
	}, a.report(h))
	a.wakeTrickle() // chapters it saved may need translating
	if b, lerr := a.store.Load(j.Slug); lerr == nil {
		h.Set(func(j *jobs.Job) { j.Title, j.Cover = b.Title, a.coverPath(b) })
	}
	if err != nil {
		return nil, err
	}
	b, err := a.store.Load(j.Slug)
	if err != nil {
		return nil, err
	}
	if res.Saved == 0 && res.Failed == 0 && !res.NextLocked {
		return nil, nil // nothing was left to do
	}
	ok, _, locked, _ := b.Counts()
	out := DownloadResult{Saved: res.Saved, Failed: res.Failed, OK: ok, Locked: locked, Total: len(b.Chapters),
		SizeBytes: a.store.Size(b.Slug), Seconds: int(time.Since(start).Seconds()),
		Found: args.Found, NextLocked: res.NextLocked, NewCount: b.NewCount()}
	a.emitRaw("downloaded", map[string]any{"slug": b.Slug, "title": b.Title, "result": out})
	return out, nil
}

// DownloadPick says which chapters of a saved novel to download.
type DownloadPick struct {
	From int `json:"from"` // numbers, inclusive (0 = no limit)
	To   int `json:"to"`
	Next int `json:"next"` // only the first so many that aren't saved (0 = all)
	// KeepUp also sets whether new chapters are downloaded (null: as it is).
	KeepUp *bool `json:"keepUp,omitempty"`
}

// DownloadChapters queues chapters of a novel that's in the library.
func (a *Service) DownloadChapters(slug string, p DownloadPick) (map[string]any, error) {
	return a.want(slug, archiver.Pick{From: p.From, To: p.To, Next: p.Next}, p.KeepUp)
}

func (a *Service) want(slug string, pick archiver.Pick, keepUp *bool) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	if pick.From > 0 && pick.To > 0 && pick.To < pick.From {
		return nil, errors.New("the last chapter is before the first one")
	}
	n := 0
	b, err := a.store.Update(slug, func(b *library.Book) error {
		n = archiver.Want(b, pick)
		if keepUp != nil {
			b.KeepUp = *keepUp
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !archiver.HasWork(b) {
		return map[string]any{"status": "nothing", "chapters": 0}, nil
	}
	r := added(a.addDownload(b, downloadArgs{SkipImages: !a.GetSettings().KeepImages}, true))
	r["chapters"] = n
	return r, nil
}

// RetryMissing queues the chapters whose last download failed, and only
// those.
func (a *Service) RetryMissing(slug string) (map[string]any, error) {
	return a.want(slug, archiver.Pick{Failed: true}, nil)
}

// RedownloadNovel queues every chapter again. Each saved copy stays until
// its new one is saved, or for good if the new one looks incomplete.
func (a *Service) RedownloadNovel(slug string) (map[string]any, error) {
	return a.want(slug, archiver.Pick{Redo: true}, nil)
}

// OpenChapter downloads one chapter now, because someone wants to read it.
// Nothing else is downloaded. mobile lets it use mobile data.
func (a *Service) OpenChapter(slug string, number int, mobile bool) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	if !mobile && !a.mayDownload() {
		return map[string]any{"status": "mobile"}, nil // ask first
	}
	id := 0
	b, err := a.store.Update(slug, func(b *library.Book) error {
		c := b.ByNumber(number)
		switch {
		case c == nil:
			return errors.New("there's no such chapter")
		case c.State == library.StateGone:
			return errors.New("the site skips this chapter")
		case c.Locked && c.State != library.StateOK:
			return errors.New("this chapter is paid on " + b.SiteName)
		case c.State == library.StateOK:
			return nil
		}
		id, c.Wanted = c.ID(), true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return map[string]any{"status": "saved"}, nil
	}
	j := withArgs(a.bookJob(b, jobs.Open), openArgs{id})
	j.Mobile = mobile
	return added(a.jobs.Add(j, true)), nil
}

func (a *Service) runOpen(ctx context.Context, h *jobs.Handle) (any, error) {
	j := h.Job()
	var args openArgs
	if err := j.Into(&args); err != nil {
		return nil, err
	}
	if err := h.Gate(ctx); err != nil {
		return nil, err
	}
	err := a.arch.DownloadChapter(ctx, j.Slug, args.ID, archiver.Options{SkipImages: !a.GetSettings().KeepImages}, a.report(h))
	a.wakeTrickle()
	return nil, err
}
