package archiver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"novelarchiver/internal/clean"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// EditsResult is what a check for edits found, by chapter ID.
type EditsResult struct {
	Edited []int `json:"edited,omitempty"` // the site's text had changed; saved again
	Kept   []int `json:"kept,omitempty"`   // the site's copy looked incomplete; ours was kept
	Unread []int `json:"unread,omitempty"` // the site's copy couldn't be read
	Same   []int `json:"same,omitempty"`
}

func (r *EditsResult) each(f func(list *[]int)) {
	for _, l := range []*[]int{&r.Edited, &r.Kept, &r.Unread, &r.Same} {
		f(l)
	}
}

// Done is how many chapters have been checked.
func (r *EditsResult) Done() int {
	n := 0
	r.each(func(l *[]int) { n += len(*l) })
	return n
}

// CheckEdits reads saved chapters on the site again and replaces those
// whose text changed. last limits it to the last so many (0 = all). It
// carries on from what res already holds, adding to it as it goes: step is
// called after each chapter, with res safe to copy until it returns.
func (a *Archiver) CheckEdits(ctx context.Context, slug string, last int, res *EditsResult, opts Options, emit Emit, step func()) error {
	b, err := a.Store.Load(slug)
	if err != nil {
		return err
	}
	done := map[int]bool{}
	res.each(func(l *[]int) {
		for _, id := range *l {
			done[id] = true
		}
	})
	var todo []library.Chapter
	for _, c := range b.Chapters {
		if c.State != library.StateOK || c.Removed || b.TOCMode == "crawl" && c.URL == "" {
			continue
		}
		todo = append(todo, c)
	}
	if last > 0 && len(todo) > last {
		todo = todo[len(todo)-last:]
	}
	total := len(todo)
	left := todo[:0:0]
	for _, c := range todo {
		if !done[c.ID()] {
			left = append(left, c)
		}
	}
	before := total - len(left)
	emit("started", map[string]any{"slug": b.Slug, "title": b.Title, "stage": "revising"})

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		at      int
		stopErr error
		novel   = NovelOf(b)
		start   = time.Now()
	)
	stop := func(err error) {
		mu.Lock()
		if stopErr == nil {
			stopErr = err
		}
		mu.Unlock()
	}
	for w := 0; w < workerCount(opts.Concurrency); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if opts.Gate != nil {
					if err := opts.Gate(ctx); err != nil {
						stop(err)
						return
					}
				}
				mu.Lock()
				if stopErr != nil || at >= len(left) {
					mu.Unlock()
					return
				}
				c := left[at]
				at++
				mu.Unlock()

				into, err := a.checkEdit(ctx, b, novel, c, opts)
				if ctx.Err() != nil {
					return
				}
				if s := a.Stops(err); s != nil {
					stop(s)
					return
				}
				mu.Lock()
				list := into(res)
				*list = append(*list, c.ID())
				n := res.Done() - before
				cur := before + n
				speed := float64(n) / math.Max(time.Since(start).Seconds(), 0.1)
				p := Progress{Stage: "revising", Current: cur, Total: total, Scraped: len(res.Edited),
					Speed:      fmt.Sprintf("%.1f ch/s", speed),
					Eta:        (time.Duration(float64(total-cur)/math.Max(speed, 0.01)) * time.Second).Round(time.Second).String(),
					Percentage: cur * 100 / max(total, 1),
					ChapterNum: c.Number, ChapterTitle: c.Title, Slug: b.Slug, Title: b.Title}
				if step != nil {
					step()
				}
				mu.Unlock()
				emit("progress", p)
			}
		}()
	}
	wg.Wait()
	res.each(func(l *[]int) { sort.Ints(*l) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return stopErr
}

// checkEdit compares one saved chapter with the site's copy, and says which
// list of the result it belongs in.
func (a *Archiver) checkEdit(ctx context.Context, b *library.Book, novel *source.Novel, c library.Chapter, opts Options) (func(*EditsResult) *[]int, error) {
	unread := func(r *EditsResult) *[]int { return &r.Unread }
	ref := source.ChapterRef{Number: c.Number, Title: c.Title, URL: c.URL, Index: c.Index}
	if c.AltURL != "" {
		ref.URL = c.AltURL
	}
	ch, err := a.Engine.FetchChapter(ctx, novel, ref)
	if err != nil {
		if errors.Is(err, source.ErrNoContent) {
			return func(r *EditsResult) *[]int { return &r.Kept }, nil
		}
		return unread, err
	}
	old, err := a.Store.ReadChapterID(b.Slug, c.ID())
	if err != nil {
		return unread, nil // deleted since the check began
	}
	if TextOf(old) == TextOf(fragment(ch, clean.Chapter(ch.HTML, ch.Title, ch.BaseURL).HTML)) {
		return func(r *EditsResult) *[]int { return &r.Same }, nil
	}
	if worse(old, ch) {
		return func(r *EditsResult) *[]int { return &r.Kept }, nil
	}
	words, err := a.saveChapter(ctx, b, c.ID(), ch, opts)
	if err != nil {
		return unread, err
	}
	_, err = a.Store.Update(b.Slug, func(b *library.Book) error {
		if c := b.ByID(c.ID()); c != nil {
			c.Revised, c.Words = time.Now().Format("2006-01-02"), words
		}
		return nil
	})
	return func(r *EditsResult) *[]int { return &r.Edited }, err
}
