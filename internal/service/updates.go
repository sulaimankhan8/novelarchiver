package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// ---- check for new chapters

// discoverFresh reads a novel's page and chapter list, not a remembered one.
func (a *Service) discoverFresh(ctx context.Context, input string, status source.StatusFunc) (*source.Novel, error) {
	a.mu.Lock()
	delete(a.lastDisc, strings.TrimSpace(input))
	a.mu.Unlock()
	n, err := a.discoverWith(ctx, input, status)
	if stop := a.arch.Stops(err); stop != nil {
		return nil, stop
	}
	return n, err
}

func (a *Service) runCheck(ctx context.Context, h *jobs.Handle) (any, error) {
	j := h.Job()
	before, err := a.store.Load(j.Slug)
	if err != nil {
		return nil, err
	}
	if j.Auto {
		// One that fails or is cut off waits 12 hours like any other,
		// instead of starting over on every launch.
		if _, err := a.store.Update(j.Slug, func(b *library.Book) error {
			b.AutoTriedAt = time.Now()
			return nil
		}); err != nil {
			return nil, err
		}
	}
	res := Checked{Slug: j.Slug, Title: before.Title, Site: before.SiteName, Auto: j.Auto, New: []int{}, Details: []string{}}
	err = a.check(ctx, before, &res)
	var checkErr *fetch.CheckError
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, fetch.ErrOffline) && !j.Auto, errors.As(err, &checkErr), fetch.IsDiskFull(err):
		return nil, err // it carries on later
	case err != nil:
		res.Error = friendly(err).Error()
	}
	a.emitRaw("checked", res)
	return nil, nil // what it found is on the chapters
}

// check does the work of runCheck. It opens no chapter that is already in
// the book, except the last one when there is no chapter list.
func (a *Service) check(ctx context.Context, before *library.Book, res *Checked) error {
	input := before.URL
	if input == "" {
		input = before.FirstChapterURL
	}
	n, err := a.discoverFresh(ctx, input, nil)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	b, info, err := a.arch.Merge(before.Slug, n, archiver.AfterCheck)
	if err != nil {
		return err
	}
	if b.TOCMode == "crawl" {
		found, err := a.arch.CheckNext(ctx, b.Slug)
		if stop := a.arch.Stops(err); stop != nil {
			return stop
		}
		if err != nil {
			return err
		}
		res.More, res.Locked = found.More, found.Locked
		if b, err = a.store.Update(b.Slug, func(b *library.Book) error { return archiver.KeepFollowing(b, found) }); err != nil {
			return err
		}
	}
	isNew := map[int]bool{}
	for _, id := range info.New {
		isNew[id] = true
	}
	for _, c := range b.Chapters {
		if isNew[c.ID()] {
			res.New = append(res.New, c.Number)
		}
	}
	res.NewLocked, res.Freed = info.NewLocked, len(info.Freed)
	res.Waiting, res.KeepUp, res.Status = b.WantedCount(), b.KeepUp, b.Status
	for what, changed := range map[string]bool{
		"title": b.Title != before.Title, "author": b.Author != before.Author,
		"description": b.Description != before.Description, "status": b.Status != before.Status,
	} {
		if changed {
			res.Details = append(res.Details, what)
		}
	}
	if archiver.HasWork(b) {
		a.addDownload(b, downloadArgs{Found: true, SkipImages: !a.GetSettings().KeepImages}, false)
	}
	if changed, err := a.arch.RefreshCover(ctx, b); err != nil {
		return err
	} else if changed {
		res.Details = append(res.Details, "cover")
	}
	sort.Strings(res.Details)
	return ctx.Err()
}

// UpdateNovel queues a check of one novel for new chapters.
func (a *Service) UpdateNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	return added(a.jobs.Add(a.bookJob(b, jobs.Check), true)), nil
}

// UpdateAll queues a check of every novel that isn't completed. auto=true
// (app start) skips novels checked in the last 12 hours.
func (a *Service) UpdateAll(auto bool) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	n, skipped := 0, 0
	for _, b := range books {
		if strings.Contains(strings.ToLower(b.Status), "complet") || b.URL == "" && b.FirstChapterURL == "" {
			skipped++
			continue
		}
		if auto && (time.Since(b.CheckedAt) < 12*time.Hour || time.Since(b.AutoTriedAt) < 12*time.Hour) {
			continue
		}
		j := a.bookJob(b, jobs.Check)
		j.Auto = auto
		a.jobs.Add(j, !auto)
		n++
	}
	return map[string]any{"queued": n, "skipped": skipped}, nil
}

// CatchUp is UpdateAll as the "check all" button uses it.
func (a *Service) CatchUp() (map[string]any, error) { return a.UpdateAll(false) }

// ---- check for edits

// CheckEdits queues a check of saved chapters for edits: the last so many,
// or all of them (0).
func (a *Service) CheckEdits(slug string, last int) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	return added(a.jobs.Add(withArgs(a.bookJob(b, jobs.Edits), editsArgs{Last: max(0, last)}), true)), nil
}

func (a *Service) runEdits(ctx context.Context, h *jobs.Handle) (any, error) {
	j := h.Job()
	var args editsArgs
	if err := j.Into(&args); err != nil {
		return nil, err
	}
	st := a.GetSettings()
	saved := time.Now()
	err := a.arch.CheckEdits(ctx, j.Slug, args.Last, &args.Res, archiver.Options{
		Concurrency: st.speed(), SkipImages: !st.KeepImages, Gate: h.Gate,
	}, a.report(h), func() {
		if time.Since(saved) > 5*time.Second {
			saved = time.Now()
			h.SetArgs(args)
		}
	})
	a.wakeTrickle()
	if err != nil {
		h.SetArgs(args) // carry on from here
		return nil, err
	}
	out := EditsSummary{Edited: a.numbers(j.Slug, args.Res.Edited), Kept: a.numbers(j.Slug, args.Res.Kept),
		Unread: a.numbers(j.Slug, args.Res.Unread), Checked: args.Res.Done()}
	a.emitRaw("edits", map[string]any{"slug": j.Slug, "title": j.Title, "result": out})
	return out, nil
}

// numbers turns chapter IDs into their numbers, in order.
func (a *Service) numbers(slug string, ids []int) []int {
	out := []int{}
	for _, id := range ids {
		if n := a.store.NumberOf(slug, id); n > 0 {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}
