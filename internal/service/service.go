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
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/browser"
	"novelarchiver/internal/export"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/lang"
	"novelarchiver/internal/library"
	"novelarchiver/internal/sites"
	"novelarchiver/internal/source"
	"novelarchiver/internal/translate"
)

// SiteBrowser is a real-browser fetcher the user can also see and use.
type SiteBrowser interface {
	fetch.Fetcher
	Show(url string) error
	Close()
}

// Service holds the library, engine and the download queue.
type Service struct {
	// Emit delivers UI events ("started", "status", "progress", "done",
	// "error", "challenge", "queue", "backup"). Set it before starting jobs.
	Emit func(event string, data any)
	// NetworkOK reports whether downloads may use the current connection
	// (Android: false on mobile data). nil means always.
	NetworkOK func() bool

	store   *library.Store
	engine  *source.Engine
	arch    *archiver.Archiver
	browser SiteBrowser
	initErr error

	mu       sync.Mutex
	settings Settings
	queue    []*job
	cur      *job
	curState *Current
	running  bool
	stopping bool
	waiting  string
	nextID   int
	cancel   context.CancelFunc
	lastDisc map[string]discovered
	search   searchCache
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
	userSites := filepath.Join(filepath.Dir(store.Root), "sites")
	reg, err := sites.Load(userSites)
	if err != nil {
		a.initErr = err
		return a
	}
	httpF := fetch.NewHTTP(fetch.Options{})
	a.store = store
	a.engine = &source.Engine{Registry: reg, HTTP: httpF}
	a.translator = translate.NewGoogle()
	a.arch = &archiver.Archiver{Engine: a.engine, Store: store, Files: httpF, Translator: a.translator}
	a.loadSettings()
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

// ChallengeMessage is what the UI shows when a human check is pending.
const ChallengeMessage = "Please complete the 'Verify you are human' check in the site window. The download continues automatically."

// Shutdown cancels the running job and closes the site browser.
func (a *Service) Shutdown() {
	a.mu.Lock()
	a.stopping = true
	a.queue = nil
	a.stopTrickle()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	if a.browser != nil {
		a.browser.Close()
	}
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

// emit sends an event and remembers the running job's latest state, so
// GetActivity can rebuild the download card after a page reload.
func (a *Service) emit(event string, data any) {
	a.mu.Lock()
	if st := a.curState; st != nil {
		switch event {
		case "progress":
			if p, ok := data.(archiver.Progress); ok {
				cp := p
				st.Progress = &cp
				st.Challenge = ""
				if p.Stage == "revising" {
					st.Phase = "revising"
				} else {
					st.Phase = "downloading"
				}
			}
		case "started":
			st.Phase = "downloading"
		case "status":
			if m, ok := data.(map[string]any); ok {
				st.Message, _ = m["message"].(string)
			}
		case "challenge":
			if m, ok := data.(map[string]any); ok {
				st.Challenge, _ = m["host"].(string)
			}
		}
	}
	a.mu.Unlock()
	a.emitRaw(event, data)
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
	LastNew    int       `json:"lastNew"`
	LastNewAt  string    `json:"lastNewAt,omitempty"`
	CrawlMode  bool      `json:"crawlMode"`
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
	if b.Vars != nil {
		fmt.Sscan(b.Vars["lastNew"], &it.LastNew)
		it.LastNewAt = b.Vars["lastNewAt"]
	}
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
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	ReaderURL string `json:"readerUrl"`
	IsClean   bool   `json:"isClean"`
	Words     int    `json:"words,omitempty"`
	Revised   string `json:"revised,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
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
	for _, c := range b.Chapters {
		d.Chapters = append(d.Chapters, ChapterRow{
			Number: c.Number, Title: c.Title, State: c.State, Error: c.Error,
			ReaderURL: fmt.Sprintf("/library/%s/%d", b.Slug, c.Number), IsClean: c.State == library.StateOK,
			Words: c.Words, Revised: c.Revised, Removed: c.Removed,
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
	n, err := a.discover(context.Background(), url)
	if err != nil {
		return nil, friendly(err)
	}
	res := &DiscoverResult{Novel: n, TotalChapters: len(n.Chapters)}
	if slug := a.store.FindByURL(n.URL); slug != "" {
		res.ExistingSlug = slug
		if b, err := a.store.Load(slug); err == nil {
			res.Downloaded, _, _, _ = b.Counts()
		}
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

func (a *Service) discover(ctx context.Context, url string) (*source.Novel, error) {
	return a.discoverWith(ctx, url, func(msg string) {
		a.emit("status", map[string]any{"message": msg})
	})
}

// discoverWith is discover with its own progress callback (nil: silent),
// sharing discover's 10-minute cache.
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
}

// StartScrape queues a download (discovering again if the preview is
// stale). Progress arrives as "started/status/progress/done/error"; the
// queue as "queue". Returns {"status": "started"|"queued"|"running", "id"}.
func (a *Service) StartScrape(opts ScrapeOptions) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.URL) == "" {
		return nil, errors.New("paste a novel or chapter link first")
	}
	j := &job{Kind: "download", URL: strings.TrimSpace(opts.URL), Opts: opts}
	a.mu.Lock()
	if d, ok := a.lastDisc[j.URL]; ok {
		j.Title = d.novel.Title
		if slug := a.store.FindByURL(d.novel.URL); slug != "" {
			if b, err := a.store.Load(slug); err == nil {
				j.Cover = a.coverPath(b)
			}
		}
	}
	a.mu.Unlock()
	if j.Title == "" {
		j.Title = j.URL
	}
	return a.enqueue(j)
}

// RetryNovel queues a full update of a stored novel: details, poster, new
// and missing chapters, then (per settings) revised chapters.
func (a *Service) RetryNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	return a.enqueue(&job{Kind: "update", Slug: b.Slug, Title: b.Title, URL: b.URL, Cover: a.coverPath(b)})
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

// RetryMissing queues a quick job that downloads only the chapters whose
// last download failed. Saved chapters aren't re-checked and chapters you
// never chose (a range download) aren't added, so retrying three failed
// chapters takes seconds, not a full pass over the novel.
func (a *Service) RetryMissing(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	return a.enqueue(&job{Kind: "update", Quick: true, Slug: b.Slug, Title: b.Title, URL: b.URL, Cover: a.coverPath(b)})
}

// UpdateNovel is RetryNovel under the name the new UI uses.
func (a *Service) UpdateNovel(slug string) (map[string]any, error) { return a.RetryNovel(slug) }

// CleanNovel is kept for older UIs; it means "update".
func (a *Service) CleanNovel(slug string) (map[string]any, error) { return a.RetryNovel(slug) }

// RedownloadNovel queues a forced re-download of every chapter.
func (a *Service) RedownloadNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	input := b.URL
	if input == "" {
		input = b.FirstChapterURL
	}
	a.mu.Lock()
	delete(a.lastDisc, strings.TrimSpace(input))
	a.mu.Unlock()
	return a.enqueue(&job{Kind: "download", URL: input, Title: b.Title, Cover: a.coverPath(b),
		Opts: ScrapeOptions{URL: input, Force: true, Concurrency: a.GetSettings().speed()}})
}

// SetReading records the reader's place (also done by the reader itself).
func (a *Service) SetReading(slug string, chapter int) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.SetReading(slug, chapter)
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

// DeleteNovel removes a novel and all its files.
func (a *Service) DeleteNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	busy := a.cur != nil && a.cur.Slug == slug
	a.mu.Unlock()
	if busy {
		return nil, errors.New("this novel is downloading. Stop the download first")
	}
	if err := a.store.DeleteBook(slug); err != nil {
		return nil, err
	}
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

// CancelTask stops the running job (the queue carries on with the next).
func (a *Service) CancelTask() error {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		a.emit("status", map[string]any{"message": "Stopping… chapters already saved are kept."})
	}
	return nil
}

// fail reports a job that ended early: "stopped" when the user cancelled,
// "error" otherwise. Both carry the novel so the UI can offer Resume.
func (a *Service) fail(ctx context.Context, err error, j *job) {
	info := map[string]any{"kind": j.Kind, "slug": j.Slug, "title": j.Title, "url": j.URL}
	if b, lerr := a.store.Load(j.Slug); j.Slug != "" && lerr == nil {
		ok, failed, locked, _ := b.Counts()
		info["ok"], info["failed"], info["locked"], info["total"] = ok, failed, locked, len(b.Chapters)
	}
	if ctx.Err() != nil {
		info["message"] = "Stopped. Everything so far is saved."
		a.emit("stopped", info)
		return
	}
	info["message"] = friendly(err).Error()
	a.emit("error", info)
}

// friendly turns engine errors into messages a reader understands.
func friendly(err error) error {
	switch {
	case errors.Is(err, fetch.ErrNeedsBrowser), errors.Is(err, browser.ErrUnsupported):
		return fmt.Errorf("%v. The site browser isn't available on this platform yet", err)
	case errors.Is(err, browser.ErrChallengeTimeout):
		return errors.New("the site's 'Verify you are human' check wasn't completed. Press Update to try again")
	case errors.Is(err, browser.ErrClosed):
		return errors.New("the site browser window was closed. Press Update to resume; it reopens automatically")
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
