package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/lang"
	"novelarchiver/internal/source"
	"novelarchiver/internal/translate"
)

// ---------- Discovery & downloads ----------

// DiscoverResult is what the preview card shows.
type DiscoverResult struct {
	*source.Novel
	TotalChapters int    `json:"totalChapters"`
	ExistingSlug  string `json:"existingSlug,omitempty"`
	// CoverData is the cover as a data: URL fetched by the engine, so it
	// shows even when the site refuses hot-linking (Cloudflare etc.).
	CoverData  string `json:"coverData,omitempty"`
	Downloaded int    `json:"downloaded"`
	// English is the title, author and description in English for a
	// Chinese / Japanese / Korean novel (nil for English novels, or when
	// translation failed).
	English *EnglishInfo `json:"english,omitempty"`
	// CheckURL is set, and nothing else, when the site wants the person to
	// verify first: call Verify with it, then try again.
	CheckURL string `json:"checkUrl,omitempty"`
	// Owned is a novel in the library that this one is, or may be, from
	// another site.
	Owned *Owned `json:"owned,omitempty"`
}

// EnglishInfo is a foreign novel's details, translated.
type EnglishInfo struct {
	Title       string `json:"title"`
	Author      string `json:"author"`
	Description string `json:"description"`
}

// DiscoverNovel accepts a novel page or chapter link and returns the
// preview (title, author, chapter count, warnings).
func (a *Service) DiscoverNovel(url string) (*DiscoverResult, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	n, err := a.discoverWith(context.Background(), url, nil)
	var check *fetch.CheckError
	if errors.As(err, &check) {
		return &DiscoverResult{CheckURL: check.URL}, nil
	}
	if err != nil {
		return nil, friendly(err)
	}
	res := &DiscoverResult{Novel: n, TotalChapters: len(n.Chapters)}
	if slug := a.store.FindByURL(n.URL); slug != "" {
		res.ExistingSlug = slug
		if b, err := a.store.Load(slug); err == nil {
			res.Downloaded, _, _, _ = b.Counts()
		}
	} else {
		res.Owned = a.shelf().find(append([]string{n.Title}, n.AltNames...), n.Author)
	}
	res.CoverData = a.coverData(n)
	if lang.NeedsTranslation(n.Language) && a.translator != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if got, err := translate.Texts(ctx, a.translator, n.Language, nil, n.Title, n.Author, n.Description); err == nil {
			res.English = &EnglishInfo{Title: got[0], Author: got[1], Description: got[2]}
		}
		cancel()
	}
	return res, nil
}

// discoverWith reads a novel's page and chapter list, or returns what it
// read in the last 10 minutes. status (may be nil) says how it's going.
func (a *Service) discoverWith(ctx context.Context, url string, status source.StatusFunc) (*source.Novel, error) {
	key := strings.TrimSpace(url)
	a.mu.Lock()
	if d, ok := a.lastDisc[key]; ok && time.Since(d.at) < 10*time.Minute {
		a.mu.Unlock()
		return d.novel, nil
	}
	a.mu.Unlock()
	n, err := a.engine.Discover(ctx, url, status)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.lastDisc[key] = discovered{n, time.Now()}
	a.mu.Unlock()
	return n, nil
}

// TranslatePause is how long Google has asked the app to wait (0: none).
func (a *Service) TranslatePause() time.Duration {
	if a.arch == nil {
		return 0
	}
	return translatorPause(a)
}

// TranslateNovel moves a foreign novel to the front of the background
// translator's line. It still goes a few chapters a minute.
func (a *Service) TranslateNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	a.translateFirst(b.Slug)
	return map[string]any{"status": "translating", "translation": a.translateStatus(b.Slug)}, nil
}

// TranslateChapter translates one saved chapter right away (the chapter
// being opened in the reader), then puts the next two at the front of the
// background translator's line.
func (a *Service) TranslateChapter(ctx context.Context, slug string, n int) error {
	if err := a.ready(); err != nil {
		return err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return err
	}
	if !a.arch.NeedsTranslation(b, n) {
		return nil // already done (a reload of ?translate=now)
	}
	err = a.arch.TranslateChapter(ctx, b, n)
	a.spend()
	var next []int
	for i, c := range b.Chapters {
		if c.Number == n {
			for _, nc := range b.Chapters[i+1 : min(i+3, len(b.Chapters))] {
				next = append(next, nc.Number)
			}
			break
		}
	}
	if len(next) > 0 {
		a.translateFirst(b.Slug, next...)
	}
	return err
}
