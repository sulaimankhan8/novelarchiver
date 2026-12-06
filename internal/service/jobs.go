package service

import (
	"context"
	"errors"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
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

// WindowBack is called when the site window can be used again (the app's
// screen opened on a phone): downloads that waited for it carry on.
func (a *Service) WindowBack() {
	if a.ready() == nil {
		a.jobs.WindowBack()
	}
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
