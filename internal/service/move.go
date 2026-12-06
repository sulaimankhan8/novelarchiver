package service

import (
	"context"
	"errors"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
)

// SiteChange is what changing a novel's site would do.
type SiteChange struct {
	archiver.Move
	URL   string `json:"url"`
	Title string `json:"title"`
	// Busy: the novel has a job, which has to be paused first. (It is, if
	// you go ahead.)
	Busy bool `json:"busy"`
	// CheckURL: the site wants the person to verify first (see Verify).
	CheckURL string `json:"checkUrl,omitempty"`
}

// PreviewSiteChange reads the novel at link and works out what changing to
// it would do. Nothing changes.
func (a *Service) PreviewSiteChange(slug, link string) (*SiteChange, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	n, err := a.discoverFresh(context.Background(), link, nil)
	var check *fetch.CheckError
	if errors.As(err, &check) {
		return &SiteChange{CheckURL: check.URL}, nil
	}
	if err != nil {
		return nil, friendly(err)
	}
	out := &SiteChange{URL: link, Title: n.Title, Busy: a.hasJob(slug)}
	out.Move, _ = archiver.PlanMove(b, n, a.places(slug))
	if out.Refused == "" {
		if other := a.store.FindByURL(n.URL); other != "" && other != slug {
			out.Refused = "You already have a separate copy from " + n.SiteName + "."
		} else if !sameBook(b, n.Title, n.AltNames, n.Author) {
			out.Refused = "The title or author is different. It looks like a different book."
		}
	}
	return out, nil
}

func (a *Service) hasJob(slug string) bool {
	for _, k := range []string{jobs.Download, jobs.Check, jobs.Open, jobs.Edits} {
		if a.jobs.Has(Novel, k, slug) {
			return true
		}
	}
	return false
}

// places are the IDs of the chapters a change of site mustn't lose.
func (a *Service) places(slug string) []int {
	r := a.store.Reading(slug)
	var ids []int
	for _, p := range []*library.Place{&r.Place, r.Back} {
		if p != nil && p.Chapter > 0 {
			ids = append(ids, a.store.FileID(slug, p.Chapter))
		}
	}
	return ids
}

// sameBook reports whether a novel with these titles and author can be b.
func sameBook(b *library.Book, title string, alt []string, author string) bool {
	mine := shelf{{slug: b.Slug, titles: map[string]bool{titleKey(b.Title): true, titleKey(b.OriginalTitle): true}, authors: map[string]bool{}}}
	for _, n := range []string{b.Author, b.OriginalAuthor} {
		if k := authorKey(n); k != "" {
			mine[0].authors[k] = true
		}
	}
	return mine.find(append([]string{title}, alt...), author) != nil
}

// ChangeSite changes a novel to the one at link, which PreviewSiteChange
// has just read. The change is made whole or not at all. Nothing is
// downloaded by it.
func (a *Service) ChangeSite(slug, link string) (*SiteChange, error) {
	plan, err := a.PreviewSiteChange(slug, link)
	if err != nil || plan.CheckURL != "" {
		return plan, err
	}
	if plan.Refused != "" {
		return nil, errors.New(plan.Refused)
	}
	n, err := a.discoverWith(context.Background(), link, nil)
	if err != nil {
		return nil, friendly(err)
	}
	return plan, a.moveBook(slug, func(b *library.Book) (*archiver.MergeInfo, error) {
		return archiver.ApplyMove(b, n, a.places(slug))
	})
}

// ChangeSiteBack returns a novel to the site it was changed from.
func (a *Service) ChangeSiteBack(slug string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.moveBook(slug, archiver.UndoMove)
}

// moveBook stops the book's jobs, so none of them can go on saving chapters
// from the site being left, and makes the change.
func (a *Service) moveBook(slug string, move func(b *library.Book) (*archiver.MergeInfo, error)) error {
	resume := a.jobs.Hold()
	defer resume()
	a.jobs.Drop(Novel, slug)
	var info *archiver.MergeInfo
	b, err := a.store.Update(slug, func(b *library.Book) (err error) {
		archiver.Unwant(b)
		info, err = move(b)
		return err
	})
	if err != nil {
		return err
	}
	if info.Renumbered {
		a.store.Renumbered(slug)
	}
	a.emitRaw("library", map[string]any{"slug": b.Slug})
	return nil
}
