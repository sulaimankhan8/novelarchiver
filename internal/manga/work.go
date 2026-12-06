package manga

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
)

// The manga side of the job list (see internal/jobs). As with novels,
// what's left to download is on the chapters themselves.

// Media is this service's name in the job list.
const Media = "manga"

type downloadArgs struct {
	// Found: a check found these chapters; nobody asked for them one by one.
	Found bool `json:"found,omitempty"`
}

type openArgs struct {
	Key int `json:"key"`
}

// DownloadResult is a finished download.
type DownloadResult struct {
	Saved     int   `json:"saved"`
	Failed    int   `json:"failed"`
	OK        int   `json:"ok"` // saved in the whole series
	Total     int   `json:"total"`
	SizeBytes int64 `json:"sizeBytes"`
	Found     bool  `json:"found"`
	NewCount  int   `json:"newCount"`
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
	b.Found = a.Found || b.Found
	return b
}

// Checked is sent as "checked" when a check for new chapters ends.
type Checked struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Site    string `json:"site"`
	Auto    bool   `json:"auto"`
	New     []int  `json:"new"` // chapter numbers
	Waiting int    `json:"waiting"`
	KeepUp  bool   `json:"keepUp"`
	Error   string `json:"error,omitempty"`
}

// ListError means a chapter list can't be right, so nothing was changed.
type ListError struct {
	Site  string
	Links bool // the chapters are there, but all their links changed
}

func (e *ListError) Error() string {
	if e.Links {
		return e.Site + " changed its chapter links, and they can't be matched to yours for certain. Nothing was changed."
	}
	return e.Site + "’s list looks incomplete. Nothing was changed."
}

// shortListWait: see the same constant for novels (internal/archiver).
const shortListWait = 24 * time.Hour

func (s *Service) startJobs() {
	s.jobs = s.opts.Jobs
	if s.jobs == nil {
		// On its own (the command-line tool): a list of its own, not saved.
		s.jobs, s.ownJobs = jobs.New(""), true
		s.jobs.MayDownload = s.opts.MayDownload
		s.jobs.OnChange = func(sn jobs.Snapshot) { s.emit("jobs", sn) }
	}
	s.jobs.Handle(Media, jobs.Runner{
		Run: s.runJob, Join: joinDownloads, Forget: s.forgetJob,
		Explain: func(err error) string { return friendly(err).Error() },
	})
	if s.ownJobs {
		s.jobs.Start()
	}
}

// Jobs is the job list the service uses.
func (s *Service) Jobs() *jobs.List { return s.jobs }

// DownloadJob is the download a series needs (false: nothing is waiting).
func (s *Service) DownloadJob(slug string) (jobs.Job, bool) {
	b, err := s.store.Load(slug)
	if err != nil || b.WantedCount() == 0 {
		return jobs.Job{}, false
	}
	return s.job(b, jobs.Download, downloadArgs{}), true
}

// AddLeftovers gives a job to series left with chapters waiting and no job
// (the app was closed between the two being saved).
func (s *Service) AddLeftovers() {
	books, _ := s.store.List()
	for _, b := range books {
		if b.WantedCount() > 0 {
			s.addDownload(b, downloadArgs{Found: b.NewCount() > 0}, false)
		}
	}
}

func (s *Service) job(b *Book, kind string, args any) jobs.Job {
	j := jobs.Job{Media: Media, Kind: kind, Slug: b.Slug, Site: "manga:" + b.SiteID, Title: b.Title, URL: b.URL, Cover: s.coverPath(b)}
	if args != nil {
		j.Args = jobs.Encode(args)
	}
	return j
}

func (s *Service) addDownload(b *Book, args downloadArgs, resume bool) {
	s.jobs.Add(s.job(b, jobs.Download, args), resume)
}

func (s *Service) runJob(ctx context.Context, h *jobs.Handle) (any, error) {
	switch h.Job().Kind {
	case jobs.Check:
		return s.runCheck(ctx, h)
	case jobs.Open:
		return s.runOpen(ctx, h)
	}
	return s.runDownload(ctx, h)
}

func (s *Service) forgetJob(j jobs.Job) {
	var open openArgs
	switch j.Kind {
	case jobs.Check:
		return
	case jobs.Open:
		if j.Into(&open) != nil || s.jobs.Has(Media, jobs.Download, j.Slug) {
			return // the download has it too
		}
	}
	_, _ = s.update(j.Slug, func(b *Book) error {
		for i := range b.Chapters {
			if c := &b.Chapters[i]; open.Key == 0 || c.Key == open.Key {
				c.Wanted = false
			}
		}
		return nil
	})
}

// stops reports an error that isn't about one chapter: the work stops, and
// whatever is left stays waiting. It returns the error to report.
func (s *Service) stops(err error) error {
	var check *fetch.CheckError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &check), errors.Is(err, fetch.ErrBlocked), errors.Is(err, browser.ErrUnsupported):
		return err
	case fetch.IsDiskFull(err):
		return fetch.ErrDiskFull
	case errors.Is(err, fetch.ErrOffline), fetch.MaybeOffline(err) && s.jobs.Online != nil && !s.jobs.Online():
		return fetch.ErrOffline
	}
	return nil
}

// ---- downloading

func (s *Service) runDownload(ctx context.Context, h *jobs.Handle) (any, error) {
	slug := h.Job().Slug
	var args downloadArgs
	_ = h.Job().Into(&args)
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	if b.CoverFile == "" {
		if err := s.refreshCover(ctx, b); err != nil {
			return nil, err
		}
	}
	st := s.GetSettings()
	var (
		mu            sync.Mutex
		tried         = map[int]bool{}
		saved, failed int
		stopErr       error
	)
	next := func() (int, bool) {
		b, err := s.store.Load(slug)
		mu.Lock()
		defer mu.Unlock()
		if err != nil && stopErr == nil {
			stopErr = err
		}
		if stopErr != nil {
			return 0, false
		}
		for _, c := range b.Chapters {
			if c.Wanted && !tried[c.Key] {
				tried[c.Key] = true
				return c.Key, true
			}
		}
		return 0, false
	}
	var wg sync.WaitGroup
	for w := 0; w < st.ChapterWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				err := h.Gate(ctx)
				if err != nil {
					return
				}
				key, ok := next()
				if !ok {
					return
				}
				state, err := s.chapter(ctx, h, slug, key)
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				switch {
				case err != nil && stopErr == nil:
					stopErr = err
				case state == StateOK:
					saved++
				case state == StateFailed:
					failed++
				}
				done, bad := saved+failed, failed
				mu.Unlock()
				waiting := 0
				if b, err := s.store.Load(slug); err == nil {
					waiting = b.WantedCount()
				}
				h.Set(func(j *jobs.Job) { j.Done, j.Failed, j.Total = done, bad, done+waiting })
			}
		}()
	}
	h.Set(func(j *jobs.Job) { j.Total = b.WantedCount() })
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stopErr != nil {
		return nil, stopErr
	}
	if saved+failed == 0 {
		return nil, nil
	}
	if b, err = s.store.Load(slug); err != nil {
		return nil, err
	}
	ok, _, _, bytes := b.Counts()
	res := DownloadResult{Saved: saved, Failed: failed, OK: ok, Total: len(b.Chapters), SizeBytes: bytes, Found: args.Found, NewCount: b.NewCount()}
	s.emit("downloaded", map[string]any{"slug": slug, "title": b.Title, "result": res})
	return res, nil
}

// chapter downloads one chapter, unless it stopped waiting meanwhile, and
// records how it went. The error is one that stops the whole job.
func (s *Service) chapter(ctx context.Context, h *jobs.Handle, slug string, key int) (string, error) {
	release, err := s.claim(ctx, slug, key)
	if err != nil {
		return "", err
	}
	defer release()
	b, err := s.store.Load(slug)
	if err != nil {
		return "", err
	}
	c := b.ByKey(key)
	if c == nil || !c.Wanted {
		return "", nil
	}
	title := c.Title
	s.emit("chapter", map[string]any{"slug": slug, "key": key, "state": "downloading"})
	res, err := s.eng.DownloadChapter(ctx, b, *c, s.store.ChapterDir(slug, key), s.GetSettings().PageWorkers, func(done, total int) {
		h.Set(func(j *jobs.Job) { j.Message = fmt.Sprintf("%s — page %d of %d", title, done, total) })
		s.emit("page", map[string]any{"slug": slug, "key": key, "done": done, "total": total})
	})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if stop := s.stops(err); stop != nil {
		return "", stop
	}
	state := StateOK
	if err != nil {
		state = StateFailed
	}
	if _, uerr := s.update(slug, func(b *Book) error {
		c := b.ByKey(key)
		if c == nil {
			return errors.New("that chapter isn't in this series any more")
		}
		c.Wanted = false
		switch {
		case err == nil:
			c.State, c.Error, c.Pages, c.Bytes, c.SavedAt = StateOK, "", res.Pages, res.Bytes, time.Now()
		case c.State == StateOK:
			c.Error = "" // a fresh copy didn't work out: ours is still there
		default:
			c.State, c.Error = StateFailed, friendly(err).Error()
		}
		return nil
	}); uerr != nil {
		if stop := s.stops(uerr); stop != nil {
			return "", stop
		}
		return "", uerr
	}
	s.emit("library", map[string]any{"slug": slug, "chapter": key})
	return state, nil
}

func (s *Service) runOpen(ctx context.Context, h *jobs.Handle) (any, error) {
	var args openArgs
	if err := h.Job().Into(&args); err != nil {
		return nil, err
	}
	if err := h.Gate(ctx); err != nil {
		return nil, err
	}
	_, err := s.chapter(ctx, h, h.Job().Slug, args.Key)
	return nil, err
}

type claimKey struct {
	slug string
	key  int
}

// claim waits until nothing else is downloading a chapter, and keeps it
// that way until the function it returns is called.
func (s *Service) claim(ctx context.Context, slug string, key int) (func(), error) {
	k := claimKey{slug, key}
	for {
		s.claimMu.Lock()
		busy, ok := s.claims[k]
		if !ok {
			if s.claims == nil {
				s.claims = map[claimKey]chan struct{}{}
			}
			done := make(chan struct{})
			s.claims[k] = done
			s.claimMu.Unlock()
			return func() {
				s.claimMu.Lock()
				delete(s.claims, k)
				s.claimMu.Unlock()
				close(done)
			}, nil
		}
		s.claimMu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Service) refreshCover(ctx context.Context, b *Book) error {
	if b.CoverURL == "" {
		return nil
	}
	name := s.eng.SaveCover(ctx, b, s.store.Dir(b.Slug))
	if name == "" {
		return nil
	}
	_, err := s.update(b.Slug, func(nb *Book) error { nb.CoverFile = name; return nil })
	if err != nil {
		if stop := s.stops(err); stop != nil {
			return stop
		}
	}
	s.emit("library", map[string]any{"slug": b.Slug})
	return err
}

// want marks chapters as waiting and queues their download.
func (s *Service) want(slug string, pick func(c *Chapter) bool) error {
	b, err := s.update(slug, func(b *Book) error {
		for i := range b.Chapters {
			if c := &b.Chapters[i]; pick(c) {
				c.Wanted = true
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if b.WantedCount() > 0 {
		s.addDownload(b, downloadArgs{}, true)
	}
	return nil
}

// Download queues chapters from..to (0 = all) of a saved series.
func (s *Service) Download(slug string, from, to int) error {
	return s.want(slug, func(c *Chapter) bool {
		return c.State != StateOK && !c.Removed && c.Number >= from && (to <= 0 || c.Number <= to)
	})
}

// DownloadKeys queues exactly these chapters of a saved series.
func (s *Service) DownloadKeys(slug string, keys []int) error {
	ask := map[int]bool{}
	for _, k := range keys {
		ask[k] = true
	}
	return s.want(slug, func(c *Chapter) bool { return ask[c.Key] && c.State != StateOK })
}

// RetryFailed queues the chapters that failed, and only those.
func (s *Service) RetryFailed(slug string) error {
	return s.want(slug, func(c *Chapter) bool { return c.State == StateFailed })
}

// Redownload queues every chapter again. Each saved one stays until its
// new copy is complete.
func (s *Service) Redownload(slug string) error {
	return s.want(slug, func(c *Chapter) bool { return !c.Removed })
}

// OpenChapter downloads one chapter now, because someone wants to read it.
// It returns "mobile" if that needs mobile data nobody has allowed yet.
func (s *Service) OpenChapter(slug string, key int, mobile bool) (string, error) {
	if may := s.jobs.MayDownload; !mobile && may != nil && !may() {
		return "mobile", nil
	}
	saved := false
	b, err := s.update(slug, func(b *Book) error {
		c := b.ByKey(key)
		if c == nil {
			return errors.New("that chapter isn't in this series")
		}
		if saved = c.State == StateOK; !saved {
			c.Wanted = true
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if saved {
		return "saved", nil
	}
	j := s.job(b, jobs.Open, openArgs{key})
	j.Mobile = mobile
	return s.jobs.Add(j, true).Status, nil
}

// ---- checking for new chapters

func (s *Service) runCheck(ctx context.Context, h *jobs.Handle) (any, error) {
	j := h.Job()
	b, err := s.store.Load(j.Slug)
	if err != nil {
		return nil, err
	}
	if j.Auto {
		if _, err := s.update(j.Slug, func(b *Book) error { b.AutoTriedAt = time.Now(); return nil }); err != nil {
			return nil, err
		}
	}
	res := Checked{Slug: j.Slug, Title: b.Title, Site: b.SiteName, Auto: j.Auto, New: []int{}}
	err = s.check(ctx, b, &res)
	var check *fetch.CheckError
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, fetch.ErrOffline) && !j.Auto, errors.As(err, &check), fetch.IsDiskFull(err):
		return nil, err // it carries on later
	case err != nil:
		res.Error = friendly(err).Error()
	}
	s.emit("checked", res)
	s.emit("library", map[string]any{"slug": j.Slug})
	return nil, nil
}

func (s *Service) check(ctx context.Context, before *Book, res *Checked) error {
	ser, err := s.eng.Discover(ctx, before.URL, nil)
	if err != nil {
		if stop := s.stops(err); stop != nil {
			return stop
		}
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var refused error
	b, err := s.update(before.Slug, func(b *Book) error {
		var fresh []int
		if fresh, refused = mergeChecked(b, ser); refused != nil {
			return nil // saves that the list was seen, and nothing else
		}
		found := map[int]bool{}
		for _, k := range fresh {
			found[k] = true
		}
		for i := range b.Chapters {
			c := &b.Chapters[i]
			if found[c.Key] {
				c.New = true
				res.New = append(res.New, c.Number)
			}
			if found[c.Key] && b.KeepUp || c.State == StateFailed {
				c.Wanted = true
			}
		}
		b.CheckedAt = time.Now()
		return nil
	})
	if err != nil {
		return err
	}
	if refused != nil {
		return refused
	}
	res.Title, res.Waiting, res.KeepUp = b.Title, b.WantedCount(), b.KeepUp
	if b.WantedCount() > 0 {
		s.addDownload(b, downloadArgs{Found: true}, false)
	}
	if b.CoverURL != before.CoverURL {
		return s.refreshCover(ctx, b)
	}
	return nil
}

// mergeChecked updates a series from a fresh discovery, unless its chapter
// list can't be right. Then it returns a *ListError, and only records that
// it saw the list. It returns the keys of new chapters.
func mergeChecked(b *Book, ser *Series) ([]int, error) {
	if err := plausible(b, ser.Chapters); err != nil {
		return nil, err
	}
	keep := func(old *string, v string) {
		if strings.TrimSpace(v) != "" {
			*old = v
		}
	}
	if ser.Title != "Untitled" {
		keep(&b.Title, ser.Title)
	}
	keep(&b.Author, ser.Author)
	keep(&b.Description, ser.Description)
	keep(&b.Status, ser.Status)
	keep(&b.CoverURL, ser.Cover)
	if ser.Vars != nil {
		b.Vars = ser.Vars
	}
	return mergeChapters(b, ser.Chapters), nil
}

// plausible checks a new chapter list against the one we know, by the same
// rules as for novels.
func plausible(b *Book, refs []ChapterRef) error {
	listed := map[string]bool{}
	h := sha1.New()
	for _, r := range refs {
		listed[chKey(r.URL, r.ID)] = true
		fmt.Fprintln(h, chKey(r.URL, r.ID))
	}
	known, found := 0, 0
	for _, c := range b.Chapters {
		if !c.Removed {
			known++
			if listed[chKey(c.URL, c.ID)] {
				found++
			}
		}
	}
	lost := known - found
	if known == 0 || found > 0 && (lost < 3 || lost*5 <= known) {
		b.Short = nil
		return nil
	}
	if len(refs) > 0 && len(refs)*5 >= known*4 {
		return &ListError{Site: b.SiteName, Links: true}
	}
	if found > 0 {
		hash := hex.EncodeToString(h.Sum(nil)[:8])
		if b.Short == nil || b.Short.Hash != hash {
			b.Short = &ShortList{hash, time.Now()}
		}
		if time.Since(b.Short.Seen) >= shortListWait {
			b.Short = nil
			return nil // it stayed that way: the chapters really are gone
		}
	}
	return &ListError{Site: b.SiteName}
}

// CheckUpdates queues a new-chapter check for one series.
func (s *Service) CheckUpdates(slug string) error {
	b, err := s.store.Load(slug)
	if err != nil {
		return err
	}
	s.jobs.Add(s.job(b, jobs.Check, nil), true)
	return nil
}

// CheckAll queues a check for every series that isn't completed. auto=true
// (app start) skips series checked in the last 12 hours.
func (s *Service) CheckAll(auto bool) int {
	books, _ := s.store.List()
	n := 0
	for _, b := range books {
		if strings.Contains(strings.ToLower(b.Status), "complet") ||
			auto && (time.Since(b.CheckedAt) < 12*time.Hour || time.Since(b.AutoTriedAt) < 12*time.Hour) {
			continue
		}
		j := s.job(b, jobs.Check, nil)
		j.Auto = auto
		s.jobs.Add(j, !auto)
		n++
	}
	return n
}

// ---- place, marks and labels

// SetReading remembers the reading place. Opening a chapter that isn't the
// next or previous one keeps the place left, in Back, unless an earlier one
// is there; opening Back's chapter returns to its page.
func (s *Service) SetReading(slug string, key, page int) error {
	_, err := s.update(slug, func(b *Book) error {
		c := b.ByKey(key)
		if c == nil {
			return errors.New("that chapter isn't in this series")
		}
		c.New = false
		switch {
		case b.ReadKey == key:
			b.ReadPage = page
		case b.Back != nil && b.Back.Key == key:
			// Chapter gave the page that was left, so it's where the reader
			// opened, unless it was asked for another.
			b.ReadKey, b.ReadPage, b.Back = key, page, nil
		default:
			if old := b.ByKey(b.ReadKey); old != nil && b.Back == nil && old.Number != c.Number-1 && old.Number != c.Number+1 {
				b.Back = &Place{b.ReadKey, b.ReadPage}
			}
			b.ReadKey, b.ReadPage = key, page
		}
		b.ReadAt = time.Now()
		return nil
	})
	return err
}

// GoBack returns to the place kept in Back, and reports its chapter's key
// (0: there was none). DropBack stays where you are instead.
func (s *Service) GoBack(slug string) (int, error) {
	key := 0
	_, err := s.update(slug, func(b *Book) error {
		if b.Back != nil {
			key = b.Back.Key
			b.ReadKey, b.ReadPage, b.ReadAt, b.Back = b.Back.Key, b.Back.Page, time.Now(), nil
		}
		return nil
	})
	return key, err
}

// DropBack forgets the place kept in Back.
func (s *Service) DropBack(slug string) error {
	_, err := s.update(slug, func(b *Book) error { b.Back = nil; return nil })
	return err
}

// MarkRead marks chapters (by key) read or unread.
func (s *Service) MarkRead(slug string, keys []int, read bool) error {
	ask := map[int]bool{}
	for _, k := range keys {
		ask[k] = true
	}
	_, err := s.update(slug, func(b *Book) error {
		for i := range b.Chapters {
			if c := &b.Chapters[i]; ask[c.Key] {
				c.Read = read
				c.New = c.New && !read
			}
		}
		return nil
	})
	return err
}

// ClearNew takes the New label off all of a series' chapters.
func (s *Service) ClearNew(slug string) error {
	_, err := s.update(slug, func(b *Book) error {
		for i := range b.Chapters {
			b.Chapters[i].New = false
		}
		return nil
	})
	return err
}

// SetKeepUp sets whether new chapters are downloaded when they're found.
func (s *Service) SetKeepUp(slug string, on bool) error {
	_, err := s.update(slug, func(b *Book) error { b.KeepUp = on; return nil })
	return err
}

// ---- upgrading

// Schema is the current version of series.json (0: before read marks, New
// labels on chapters and Keep up to date).
const Schema = 2

// migrate brings every series saved by older versions up to date.
func (s *Service) migrate() {
	books, _ := s.store.List()
	for _, b := range books {
		s.recover(b.Slug)
		_ = Migrate(s.store, b.Slug, s.settings.AutoDownloadNew)
	}
}

// Migrate brings a series saved by an older version up to date. Nothing
// becomes waiting to download. autoDownload is the old setting that Keep up
// to date replaces. Nothing else may be changing the series.
func Migrate(st *Store, slug string, autoDownload bool) error {
	b, err := st.Load(slug)
	if err != nil || b.Schema >= Schema {
		return err
	}
	b.Schema = Schema
	at, last := 0, len(b.Chapters)
	if c := b.ByKey(b.ReadKey); c != nil {
		at = c.Number
	}
	fresh := b.NewChapters // the old label covered the last so many
	for i := len(b.Chapters) - 1; i >= 0; i-- {
		c := &b.Chapters[i]
		c.Read = at > 0 && (c.Number < at || c.Number == at && at >= last)
		if fresh > 0 && !c.Removed {
			c.New = c.Number > at
			fresh--
		}
	}
	b.KeepUp = autoDownload && newestSaved(b)
	b.NewChapters = 0
	return st.Save(b)
}

func newestSaved(b *Book) bool {
	for i := len(b.Chapters) - 1; i >= 0; i-- {
		if c := b.Chapters[i]; !c.Removed {
			return c.State == StateOK
		}
	}
	return false
}

// recover puts back a chapter's old pages if the app was closed between
// setting them aside and putting the new ones in place.
func (s *Service) recover(slug string) {
	dir := filepath.Join(s.store.Dir(slug), "ch")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".old")
		if !ok {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			_ = os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, name))
		} else {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
