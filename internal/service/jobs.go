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

// The novel side of the job list (see internal/jobs). What's left to
// download is on the chapters themselves; a job only says to get on with it.

// Novel is this service's name in the job list.
const Novel = "novel"

// downloadArgs is a download's Args.
type downloadArgs struct {
	SkipImages  bool `json:"skipImages,omitempty"`
	Concurrency int  `json:"concurrency,omitempty"`
	// Found: a check found these chapters; nobody asked for them one by one.
	Found bool `json:"found,omitempty"`
	// Add is set until a pasted link has been added to the library.
	Add *addArgs `json:"add,omitempty"`
}

type addArgs struct {
	From       int   `json:"from,omitempty"`
	To         int   `json:"to,omitempty"`
	FromPasted bool  `json:"fromPasted,omitempty"`
	Force      bool  `json:"force,omitempty"`
	KeepUp     *bool `json:"keepUp,omitempty"`
}

type openArgs struct {
	ID int `json:"id"`
}

// editsArgs is a check for edits: how far back to look, and what it has
// found so far.
type editsArgs struct {
	Last int                  `json:"last"`
	Res  archiver.EditsResult `json:"res"`
}

// DownloadResult is a finished download.
type DownloadResult struct {
	Saved      int   `json:"saved"`  // by this job
	Failed     int   `json:"failed"` // by this job
	OK         int   `json:"ok"`     // in the whole book
	Locked     int   `json:"locked"`
	Total      int   `json:"total"`
	SizeBytes  int64 `json:"sizeBytes"`
	Seconds    int   `json:"seconds"`
	Found      bool  `json:"found"`      // they were new chapters a check found
	NextLocked bool  `json:"nextLocked"` // the next chapter is paid
	NewCount   int   `json:"newCount"`
}

// joinDownloads is what two runs of one download did, together.
func joinDownloads(earlier, later any) any {
	a, ok := earlier.(DownloadResult)
	b, both := later.(DownloadResult)
	if !ok || !both {
		return later
	}
	b.Saved += a.Saved
	b.Failed += a.Failed
	b.Seconds += a.Seconds
	b.Found = a.Found || b.Found
	return b
}

// EditsSummary is a finished check for edits, by chapter number.
type EditsSummary struct {
	Edited  []int `json:"edited"`
	Kept    []int `json:"kept"`
	Unread  []int `json:"unread"`
	Checked int   `json:"checked"`
}

// Checked is sent as "checked" when a check for new chapters ends.
type Checked struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Site  string `json:"site"`
	Auto  bool   `json:"auto"`
	// New are the numbers of the chapters found (locked ones included).
	New       []int    `json:"new"`
	NewLocked int      `json:"newLocked"`
	Freed     int      `json:"freed"`  // were paid, now free
	More      bool     `json:"more"`   // no chapter list: there is at least one more
	Locked    bool     `json:"locked"` // ...and it's paid
	Waiting   int      `json:"waiting"`
	KeepUp    bool     `json:"keepUp"`
	Details   []string `json:"details"` // title, author, description, status, cover
	Status    string   `json:"status"`
	// Error says why it couldn't be checked.
	Error string `json:"error,omitempty"`
}

// Jobs is the list shared by novels and manga.
func (a *Service) Jobs() *jobs.List { return a.jobs }

// StartJobs lets jobs run. Call it once everything that has jobs is ready.
func (a *Service) StartJobs() {
	if a.ready() != nil {
		return
	}
	// Chapters left waiting with no job (the app was closed between the
	// two being saved) get one.
	books, _ := a.store.List()
	for _, b := range books {
		if archiver.HasWork(b) {
			a.addDownload(b, downloadArgs{Found: b.NewCount() > 0}, false)
		}
	}
	a.jobs.Start()
}

func (a *Service) startJobs() {
	a.jobs = jobs.New(a.besideLibrary("jobs.json"))
	a.jobs.MayDownload = a.mayDownload
	a.jobs.Online = a.online
	a.jobs.OnChange = func(s jobs.Snapshot) { a.emitRaw("jobs", s) }
	a.jobs.Handle(Novel, jobs.Runner{
		Run: a.runJob, Join: joinDownloads, Forget: a.forgetJob,
		Explain: func(err error) string { return friendly(err).Error() },
	})
}

// mayDownload is "Only on Wi-Fi".
func (a *Service) mayDownload() bool {
	return !a.GetSettings().WifiOnly || a.NetworkOK == nil || a.NetworkOK()
}

func (a *Service) runJob(ctx context.Context, h *jobs.Handle) (any, error) {
	switch h.Job().Kind {
	case jobs.Check:
		return a.runCheck(ctx, h)
	case jobs.Open:
		return a.runOpen(ctx, h)
	case jobs.Edits:
		return a.runEdits(ctx, h)
	}
	return a.runDownload(ctx, h)
}

// forgetJob: a cancelled job's chapters no longer wait.
func (a *Service) forgetJob(j jobs.Job) {
	if j.Slug == "" {
		return
	}
	switch j.Kind {
	case jobs.Download:
		_, _ = a.store.Update(j.Slug, func(b *library.Book) error {
			archiver.Unwant(b)
			return nil
		})
	case jobs.Open:
		var args openArgs
		if j.Into(&args) == nil && !a.jobs.Has(Novel, jobs.Download, j.Slug) {
			_, _ = a.store.Update(j.Slug, func(b *library.Book) error {
				if c := b.ByID(args.ID); c != nil {
					c.Wanted = false
				}
				return nil
			})
		}
	}
	a.wakeTrickle()
}

// report passes a job's progress on to the list and the page.
func (a *Service) report(h *jobs.Handle) archiver.Emit {
	return func(event string, data any) {
		switch d := data.(type) {
		case archiver.Progress:
			h.Set(func(j *jobs.Job) {
				j.Done, j.Total, j.Failed, j.Progress, j.Message = d.Current, d.Total, d.Failed, d, ""
			})
		case map[string]any:
			if m, ok := d["message"].(string); ok && event == "status" {
				h.Set(func(j *jobs.Job) { j.Message = m })
			}
		}
		if event == "chapter" {
			a.emitRaw(event, data)
		}
	}
}

func (a *Service) bookJob(b *library.Book, kind string) jobs.Job {
	return jobs.Job{Media: Novel, Kind: kind, Slug: b.Slug, Site: b.SiteID, Title: b.Title, URL: b.URL, Cover: a.coverPath(b)}
}

// added is what the methods that queue a job return.
func added(r jobs.Added) map[string]any { return map[string]any{"status": r.Status, "id": r.ID} }

func withArgs(j jobs.Job, args any) jobs.Job {
	j.Args = jobs.Encode(args)
	return j
}

func (a *Service) addDownload(b *library.Book, args downloadArgs, resume bool) jobs.Added {
	if args.Concurrency == 0 {
		args.Concurrency = a.GetSettings().speed()
	}
	return a.jobs.Add(withArgs(a.bookJob(b, jobs.Download), args), resume)
}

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

// ---- what the job list's buttons do

// GetJobs returns the job list. Changes arrive as "jobs" events.
func (a *Service) GetJobs() jobs.Snapshot {
	if a.jobs == nil {
		return jobs.Snapshot{Jobs: []jobs.Job{}, Finished: []jobs.Result{}}
	}
	return a.jobs.Snapshot()
}

// JobAction does one thing to the list: pause, resume, cancel, mobile, or
// clear with a job's ID; up or down with the ID of a waiting one; or
// pauseAll, resumeAll, resumeTogether, cancelAll, clearAll or limit (paused
// by Android's daily limit).
func (a *Service) JobAction(action string, id int) error {
	if err := a.ready(); err != nil {
		return err
	}
	l := a.jobs
	switch action {
	case "pause":
		l.Pause(id)
	case "resume":
		l.Resume(id)
	case "cancel":
		l.Cancel(id)
	case "mobile":
		l.UseMobile(id)
	case "clear":
		l.ClearFinished(id)
	case "up":
		l.Move(id, -1)
	case "down":
		l.Move(id, 1)
	case "pauseAll":
		l.PauseAll(jobs.ByYou)
	case "resumeAll":
		l.ResumeAll(false)
	case "resumeTogether":
		l.ResumeAll(true)
	case "limit":
		l.PauseAll(jobs.Limit)
	case "cancelAll":
		l.CancelAll()
	case "clearAll":
		l.ClearFinished(0)
	default:
		return errors.New("unknown job action " + action)
	}
	return nil
}

func (a *Service) coverPath(b *library.Book) string {
	if b.CoverFile != "" {
		return "/library/" + b.Slug + "/cover"
	}
	return ""
}
