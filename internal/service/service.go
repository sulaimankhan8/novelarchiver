// Package service is the platform-neutral application layer shared by the
// desktop (Wails) app and the Android app: library queries, discovery,
// download jobs and storage actions. Platforms supply an event sink and,
// optionally, a site browser.
package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/browser"
	"novelarchiver/internal/export"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/lang"
	"novelarchiver/internal/library"
	"novelarchiver/internal/manga"
	"novelarchiver/internal/sites"
	"novelarchiver/internal/source"
	"novelarchiver/internal/translate"
)

// SiteBrowser is a real-browser fetcher the user can also see and use.
type SiteBrowser interface {
	fetch.Fetcher
	Show(url string) error
	// Verify opens the window at url for the person to complete the site's
	// check, and waits until the site lets the app in (nil) or the window
	// is closed (browser.ErrClosed).
	Verify(ctx context.Context, url string) error
	Close()
}

// Service holds the library, engine and the job list.
type Service struct {
	// Emit delivers UI events. Set it before StartJobs.
	//
	//	jobs        the job list changed (jobs.Snapshot)
	//	chapter     a chapter's state was recorded (archiver.ChapterEvent)
	//	checked     a check for new chapters ended (Checked)
	//	downloaded  a download finished
	//	edits       a check for edits finished
	//	library     a book was added or changed
	//	translated  a chapter was translated
	//	backup      progress of a backup or restore
	Emit func(event string, data any)
	// NetworkOK reports whether downloads may use the current connection
	// (Android: false on mobile data). nil means always.
	NetworkOK func() bool

	store   *library.Store
	engine  *source.Engine
	arch    *archiver.Archiver
	browser SiteBrowser
	initErr error

	jobs  *jobs.List
	manga *manga.Service // for backups (nil: no manga)

	mu           sync.Mutex
	settings     Settings
	lastDisc     map[string]discovered
	cancelVerify context.CancelFunc // ends the check being waited for
	stopLong     context.CancelFunc // stops the backup or restore
	search       searchCache
	// translator puts Chinese / Japanese / Korean novels into English.
	translator *translate.Google
	// tr translates saved chapters in the background, a few a minute.
	tr *trickler
}

type discovered struct {
	novel *source.Novel
	at    time.Time
}

// New opens the library at root (library.DefaultRoot() on desktop).
// Errors are reported by every method, so the UI can still start.
func New(root string) *Service {
	a := &Service{lastDisc: map[string]discovered{}}
	store, err := library.Open(root)
	if err != nil {
		a.initErr = err
		return a
	}
	// If a restore was cut off, put everything back first. A library that's
	// part old and part restored mustn't be used.
	a.store = store
	if err := a.undoRestore(); err != nil {
		a.store = nil
		a.initErr = fmt.Errorf("a restore was cut off, and couldn't be undone yet: %w. Close any program using the library folder, then start InkShelfs again", err)
		return a
	}
	_ = os.RemoveAll(a.besideLibrary("restore"))
	userSites := filepath.Join(filepath.Dir(store.Root), "sites")
	reg, err := sites.Load(userSites)
	if err != nil {
		a.store = nil
		a.initErr = err
		return a
	}
	httpF := fetch.NewHTTP(fetch.Options{})
	a.engine = &source.Engine{Registry: reg, HTTP: httpF}
	a.translator = translate.NewGoogle()
	a.arch = &archiver.Archiver{Engine: a.engine, Store: store, Files: httpF, Translator: a.translator}
	a.arch.Online = a.online
	// Books from older versions first: everything after relies on it. One
	// that can't be brought up to date is tried again before each change.
	_ = store.MigrateAll()
	a.loadSettings()
	a.startJobs()
	a.startTrickle()
	return a
}

// SetBrowser plugs in the platform's site browser (WebView2 on Windows,
// Android WebView on phones).
func (a *Service) SetBrowser(b SiteBrowser) {
	a.browser = b
	if a.engine != nil {
		a.engine.Browser = b
	}
}

// LibraryRoot is the absolute library folder ("" if it failed to open).
func (a *Service) LibraryRoot() string {
	if a.store == nil {
		return ""
	}
	return a.store.Root
}

// Store exposes the library (for the reader handler).
func (a *Service) Store() *library.Store { return a.store }

// Shutdown stops the jobs (they carry on next time) and closes the site
// browser.
func (a *Service) Shutdown() {
	a.CancelVerify()
	a.stopTrickle()
	if a.jobs != nil {
		a.jobs.Stop()
	}
	if a.browser != nil {
		a.browser.Close()
	}
}

// Verify opens the site window so the person can complete a site's check.
// When the site lets the app in, every job that was stopped by its check
// carries on. It returns false if the window was closed first.
func (a *Service) Verify(url string) (bool, error) {
	if err := a.ready(); err != nil {
		return false, err
	}
	if a.browser == nil {
		return false, browser.ErrUnsupported
	}
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return false, errors.New("that isn't a site's address")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.mu.Lock()
	if a.cancelVerify != nil {
		a.cancelVerify() // one at a time: the newest
	}
	a.cancelVerify = cancel
	a.mu.Unlock()
	err := a.browser.Verify(ctx, url)
	switch {
	case errors.Is(err, browser.ErrClosed), ctx.Err() != nil:
		return false, nil
	case err != nil:
		return false, friendly(err)
	}
	a.jobs.Verified(url)
	return true, nil
}

// CancelVerify closes a check that is being waited for ("Not now").
func (a *Service) CancelVerify() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelVerify != nil {
		a.cancelVerify()
		a.cancelVerify = nil
	}
}

// online reports whether there is an internet connection: whether any of a
// few sites the app knows can be looked up. It's asked only when a request
// has just failed.
func (a *Service) online() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	found := make(chan bool, 4)
	n := 0
	for _, p := range a.engine.Registry.Profiles {
		if n == cap(found) {
			break
		}
		if len(p.Domains) == 0 {
			continue
		}
		n++
		go func(host string) {
			addrs, err := net.DefaultResolver.LookupHost(ctx, host)
			found <- err == nil && len(addrs) > 0
		}(p.Domains[0])
	}
	for ; n > 0; n-- {
		if <-found {
			return true
		}
	}
	return false
}

// OpenSiteBrowser shows the site browser window at url, so the user can
// complete a human check or sign in before downloading.
func (a *Service) OpenSiteBrowser(url string) error {
	if a.browser == nil {
		return browser.ErrUnsupported
	}
	if url != "" && !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return errors.New("enter a full https:// link")
	}
	return a.browser.Show(url)
}

func (a *Service) emitRaw(event string, data any) {
	if a.Emit != nil {
		a.Emit(event, data)
	}
}

func (a *Service) ready() error {
	if a.initErr != nil {
		return fmt.Errorf("library could not start: %w", a.initErr)
	}
	return nil
}

// ---------- Library ----------

// NovelItem is a library card.
type NovelItem struct {
	Slug          string `json:"slug"`
	Title         string `json:"title"`
	Author        string `json:"author"`
	Cover         string `json:"cover"`
	Description   string `json:"description"`
	URL           string `json:"url"`
	Site          string `json:"site"`
	TotalChapters int    `json:"totalChapters"`
	RawCount      int    `json:"rawCount"`
	CleanCount    int    `json:"cleanCount"`
	FailedCount   int    `json:"failedCount"`
	LockedCount   int    `json:"lockedCount"`
	GoneCount     int    `json:"goneCount"`
	// UntranslatedCount is saved chapters of a foreign novel with no
	// English copy yet; TitleUntranslated, its title is still the original.
	UntranslatedCount int  `json:"untranslatedCount"`
	TitleUntranslated bool `json:"titleUntranslated"`
	// Translation says how the background translator is getting on (set
	// while something is left to translate).
	Translation *TranslateStatus `json:"translation,omitempty"`
	HasIndex    bool             `json:"hasIndex"`
	CatalogURL  string           `json:"catalogUrl"`
	SizeBytes   int64            `json:"sizeBytes"`
	SizeMb      string           `json:"sizeMb"`

	Status     string    `json:"status,omitempty"` // Ongoing, Completed, ...
	PendingCnt int       `json:"pendingCount"`
	RemovedCnt int       `json:"removedCount"`
	RevisedCnt int       `json:"revisedCount"`
	LastRead   int       `json:"lastRead"`
	LastReadAt time.Time `json:"lastReadAt"`
	// ListenedAt is when listen mode last played this book (zero: never).
	ListenedAt time.Time `json:"listenedAt,omitempty"`
	AddedAt    time.Time `json:"addedAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
	CheckedAt  time.Time `json:"checkedAt"`
	CrawlMode  bool      `json:"crawlMode"`

	// New chapters: how many, the numbers they run from and to, and how
	// many of them are saved.
	NewCount int `json:"newCount"`
	NewFirst int `json:"newFirst,omitempty"`
	NewLast  int `json:"newLast,omitempty"`
	NewSaved int `json:"newSaved"`
	// NewGet is how many of them can be downloaded now: not saved, paid,
	// gone or already waiting. NewPaid is how many are paid on the site.
	NewGet  int `json:"newGet"`
	NewPaid int `json:"newPaid"`
	// More: the site has no chapter list, and there's at least one more.
	More    bool `json:"more"`
	Waiting int  `json:"waiting"` // chapters waiting to download
	KeepUp  bool `json:"keepUp"`
	// ReadCount is how many chapters were read to the end; Finished, that
	// every chapter that can be read was; NextUnread, what to read next.
	ReadCount  int  `json:"readCount"`
	Finished   bool `json:"finished"`
	NextUnread int  `json:"nextUnread,omitempty"`
	// Para and Off are the line in LastRead; Back is the place left by
	// jumping to another chapter.
	Para int            `json:"para,omitempty"`
	Off  float64        `json:"off,omitempty"`
	Back *library.Place `json:"back,omitempty"`
	// CanGoBack names the site the book was changed from.
	CanGoBack string `json:"canGoBack,omitempty"`
}

func (a *Service) item(b *library.Book) NovelItem {
	ok, failed, locked, pending := b.Counts()
	size := a.store.Size(b.Slug)
	// The saved poster, else the site's poster link (works online; if it
	// fails to load, offline or hot-link blocked, the UI draws a cover).
	cover := a.coverPath(b)
	if cover == "" {
		cover = b.CoverURL
	}
	removed, revised := 0, 0
	for _, c := range b.Chapters {
		if c.Removed {
			removed++
		}
		if c.Revised != "" {
			revised++
		}
	}
	r := a.store.Reading(b.Slug)
	it := NovelItem{
		Slug: b.Slug, Title: b.Title, Author: b.Author, Cover: cover, Description: b.Description,
		URL: b.URL, Site: b.SiteName, TotalChapters: len(b.Chapters),
		RawCount: ok, CleanCount: ok, FailedCount: failed, LockedCount: locked, GoneCount: b.GoneCount(),
		UntranslatedCount: a.untranslated(b), TitleUntranslated: b.Foreign() && b.OriginalTitle != "" && b.Title == b.OriginalTitle,
		HasIndex: ok > 0, CatalogURL: "/library/" + b.Slug + "/",
		SizeBytes: size, SizeMb: fmt.Sprintf("%.1f MB", float64(size)/(1<<20)),
		Status: b.Status, PendingCnt: pending, RemovedCnt: removed, RevisedCnt: revised,
		LastRead: r.Chapter, LastReadAt: r.At, ListenedAt: r.ListenedAt, AddedAt: b.AddedAt, UpdatedAt: b.UpdatedAt, CheckedAt: b.CheckedAt,
		CrawlMode: b.TOCMode == "crawl",
	}
	if b.Translating() && (it.UntranslatedCount > 0 || it.TitleUntranslated) {
		it.Translation = a.translateStatus(b.Slug)
	}
	it.More, it.Waiting, it.KeepUp = b.NextURL != "", b.WantedCount(), b.KeepUp
	it.Para, it.Off, it.Back = r.Para, r.Off, r.Back
	if b.Previous != nil {
		it.CanGoBack = b.Previous.SiteName
	}
	can, read := 0, 0
	first := 0 // the first unread chapter anywhere, for someone who skipped some
	for _, c := range b.Chapters {
		if c.New {
			if it.NewCount == 0 {
				it.NewFirst = c.Number
			}
			it.NewCount, it.NewLast = it.NewCount+1, c.Number
			switch {
			case c.State == library.StateOK:
				it.NewSaved++
			case c.State == library.StateLocked:
				it.NewPaid++
			case c.State != library.StateGone && !c.Wanted:
				it.NewGet++
			}
		}
		if c.State == library.StateLocked || c.State == library.StateGone {
			continue
		}
		can++
		if r.HasRead(c.ID()) {
			read++
			continue
		}
		if first == 0 {
			first = c.Number
		}
		if it.NextUnread == 0 && c.Number >= r.Chapter {
			it.NextUnread = c.Number
		}
	}
	if it.NextUnread == 0 {
		it.NextUnread = first
	}
	it.ReadCount, it.Finished = read, can > 0 && read == can
	return it
}

// GetNovels lists the library.
func (a *Service) GetNovels() ([]NovelItem, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]NovelItem, 0, len(books))
	for _, b := range books {
		out = append(out, a.item(b))
	}
	return out, nil
}

// NovelDetail is GetNovel's result.
type NovelDetail struct {
	NovelItem
	ImageBytes int64        `json:"imageBytes"`
	Chapters   []ChapterRow `json:"chapters"`
}

// ChapterRow is one TOC row for the details panel.
type ChapterRow struct {
	ID        int    `json:"id"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	ReaderURL string `json:"readerUrl"`
	IsClean   bool   `json:"isClean"`
	Words     int    `json:"words,omitempty"`
	Revised   string `json:"revised,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
	Waiting   bool   `json:"waiting,omitempty"`
	New       bool   `json:"new,omitempty"`
	Read      bool   `json:"read,omitempty"`
	Original  bool   `json:"original,omitempty"` // not in English yet
}

// GetNovel returns a book with its chapter list.
func (a *Service) GetNovel(slug string) (*NovelDetail, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	d := &NovelDetail{NovelItem: a.item(b), ImageBytes: a.store.ImageBytes(b.Slug), Chapters: []ChapterRow{}}
	r := a.store.Reading(b.Slug)
	for _, c := range b.Chapters {
		d.Chapters = append(d.Chapters, ChapterRow{
			ID: c.ID(), Number: c.Number, Title: c.Title, State: c.State, Error: c.Error,
			ReaderURL: fmt.Sprintf("/library/%s/%d", b.Slug, c.Number), IsClean: c.State == library.StateOK,
			Words: c.Words, Revised: c.Revised, Removed: c.Removed,
			Waiting: c.Wanted, New: c.New, Read: r.HasRead(c.ID()),
			Original: c.State == library.StateOK && b.Translating() && !c.Translated,
		})
	}
	return d, nil
}

// SystemStats are library totals.
type SystemStats struct {
	TotalNovels        int    `json:"totalNovels"`
	TotalRawChapters   int    `json:"totalRawChapters"`
	TotalCleanChapters int    `json:"totalCleanChapters"`
	TotalBytes         int64  `json:"totalBytes"`
	SizeMb             string `json:"sizeMb"`
	LibraryPath        string `json:"libraryPath"`
}

// GetSystemStats sums the library.
func (a *Service) GetSystemStats() (*SystemStats, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	s := &SystemStats{TotalNovels: len(books), LibraryPath: a.store.Root}
	for _, b := range books {
		ok, _, _, _ := b.Counts()
		s.TotalRawChapters += ok
		s.TotalCleanChapters += ok
		s.TotalBytes += a.store.Size(b.Slug)
	}
	s.SizeMb = fmt.Sprintf("%.1f MB", float64(s.TotalBytes)/(1<<20))
	return s, nil
}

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

// SetReading records the chapter that was opened (also done by the reader).
func (a *Service) SetReading(slug string, chapter int) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.SetReading(slug, chapter)
}

// SetLine records the line being read: the paragraph at the top of the
// screen, and how far through it the top is (0 to 1).
func (a *Service) SetLine(slug string, chapter, para int, off float64) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.SetLine(slug, chapter, para, off)
}

// MarkRead marks chapters from..to (inclusive) read or unread.
func (a *Service) MarkRead(slug string, from, to int, read bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.MarkRead(slug, from, to, read)
}

// GoBack returns to the place left by jumping to another chapter, and
// returns its chapter number (0: there was none). DropBack forgets it.
func (a *Service) GoBack(slug string) (int, error) {
	if err := a.ready(); err != nil {
		return 0, err
	}
	return a.store.GoBack(slug)
}

// DropBack forgets the place left by jumping to another chapter.
func (a *Service) DropBack(slug string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.DropBack(slug)
}

// ClearNew takes the New label off all of a novel's chapters.
func (a *Service) ClearNew(slug string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.ClearNew(slug)
}

// SetKeepUp sets whether new chapters are downloaded when they're found.
// Turning it on downloads nothing by itself.
func (a *Service) SetKeepUp(slug string, on bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	_, err := a.store.Update(slug, func(b *library.Book) error {
		b.KeepUp = on
		return nil
	})
	return err
}

// AuditNovel reports chapter states.
func (a *Service) AuditNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	ok, failed, locked, pending := b.Counts()
	var invalid []int
	for _, c := range b.Chapters {
		if c.State == library.StateFailed || c.State == library.StatePending {
			invalid = append(invalid, c.Number)
		}
	}
	return map[string]any{
		"total": len(b.Chapters), "validCount": ok, "invalidCount": failed + pending,
		"failed": failed, "pending": pending, "locked": locked, "invalid": invalid,
	}, nil
}

func (a *Service) untranslated(b *library.Book) int {
	if a.arch == nil {
		return 0
	}
	return a.arch.Untranslated(b)
}

// DeleteNovel stops a novel's jobs, then removes it and all its files.
func (a *Service) DeleteNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	a.jobs.Drop(Novel, slug)
	if err := a.store.DeleteBook(slug); err != nil {
		return nil, err
	}
	a.emitRaw("library", map[string]any{"slug": slug, "deleted": true})
	return map[string]any{"success": true, "slug": slug}, nil
}

// DeleteChapters frees space by deleting downloaded chapters from..to.
func (a *Service) DeleteChapters(slug string, from, to int) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	n, err := a.store.DeleteChapters(slug, from, to)
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": n, "sizeBytes": a.store.Size(slug)}, nil
}

// DeleteImages removes a novel's chapter images.
func (a *Service) DeleteImages(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	if err := a.store.DeleteImages(slug); err != nil {
		return nil, err
	}
	return map[string]any{"sizeBytes": a.store.Size(slug)}, nil
}

// friendly turns engine errors into messages a reader understands.
func friendly(err error) error {
	switch {
	case errors.Is(err, fetch.ErrNeedsBrowser), errors.Is(err, browser.ErrUnsupported):
		return fmt.Errorf("%v. The site browser isn't available on this platform yet", err)
	case errors.Is(err, fetch.ErrOffline):
		return errors.New("You're offline. Check your internet connection, then try again.")
	case fetch.IsDiskFull(err):
		return errors.New("Storage is full. Free up some space, then try again.")
	case errors.Is(err, browser.ErrClosed):
		return errors.New("the site window was closed. Try again; it reopens by itself")
	case errors.Is(err, fetch.ErrBlocked):
		return errors.New("the site showed a bot check or refused access. Open it in your browser to confirm it works, then try again")
	}
	var he *fetch.HTTPError
	if errors.As(err, &he) && he.Status == 404 {
		return errors.New("that page doesn't exist (404). Check the link")
	}
	return err
}

// ExportResult describes a written EPUB.
type ExportResult struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`
	Chapters int    `json:"chapters"`
	Images   int    `json:"images"`
	SizeMb   string `json:"sizeMb"`
}

// EPUBFileName suggests a file name for a novel's EPUB.
func (a *Service) EPUBFileName(slug string) string {
	if a.store == nil {
		return "novel.epub"
	}
	if b, err := a.store.Load(slug); err == nil {
		return export.FileName(b.Title)
	}
	return export.FileName(slug)
}

// ExportEPUB writes the downloaded chapters (from..to, 0 = all) of a novel
// to dest as an EPUB file.
func (a *Service) ExportEPUB(slug, dest string, from, to int) (*ExportResult, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	res, err := export.EPUBFile(a.store, slug, dest, export.Options{From: from, To: to})
	if err != nil {
		return nil, err
	}
	return &ExportResult{Path: dest, FileName: filepath.Base(dest), Chapters: res.Chapters, Images: res.Images,
		SizeMb: fmt.Sprintf("%.1f MB", float64(res.Bytes)/(1<<20))}, nil
}

// coverData fetches the preview cover (plain HTTP, then the site browser)
// and returns it as a data: URL, or "" if it can't be fetched.
func (a *Service) coverData(n *source.Novel) string {
	if n.Cover == "" || a.arch == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	page, err := a.arch.GetFile(ctx, n.Cover, n.URL)
	if err != nil || len(page.Body) > 3<<20 {
		return ""
	}
	ct := page.Header.Get("Content-Type")
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = ct[:i]
	}
	if !strings.HasPrefix(ct, "image/") {
		ct = http.DetectContentType(page.Body)
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(page.Body)
}
