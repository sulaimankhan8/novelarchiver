package manga

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
)

// SiteWindow is the site browser a host app can share.
type SiteWindow = siteBrowser

type siteBrowser interface {
	fetch.Fetcher
	Show(string) error
	Close()
}

// ServiceOptions configure a Service.
type ServiceOptions struct {
	NoBrowser bool
	// Browser, when set, is a site window shared with the rest of the app
	// (one Cloudflare session for novels and manga). The service never
	// closes a shared window.
	Browser  SiteWindow
	OnStatus func(string)
	// Emit receives events for the UI: "library", "chapter", "page",
	// "checked", "downloaded", "status" (and "jobs" without Jobs).
	Emit func(event string, data any)
	// Jobs is the job list shared with the rest of the app. Without one,
	// the service makes its own.
	Jobs *jobs.List
	// MayDownload is for the service's own job list: false holds downloads
	// until it turns true.
	MayDownload func() bool
}

// Settings are the user's preferences (settings.json beside the library).
type Settings struct {
	ChapterWorkers  int    `json:"chapterWorkers"`  // chapters downloaded at once
	PageWorkers     int    `json:"pageWorkers"`     // pages per chapter at once
	AutoDownloadNew bool   `json:"autoDownloadNew"` // Keep up to date starts on for new series
	CheckOnOpen     bool   `json:"checkOnOpen"`     // check for new chapters at start
	ReadMode        string `json:"readMode"`        // strip, rtl, ltr, spread
	Notify          bool   `json:"notify"`
}

func defaultSettings() Settings {
	return Settings{ChapterWorkers: 2, PageWorkers: 4, AutoDownloadNew: true, CheckOnOpen: true, ReadMode: "strip", Notify: true}
}

// Service is the whole app minus the window: library, queue, engine.
type Service struct {
	store *Store
	eng   *Engine
	win   siteBrowser
	opts  ServiceOptions

	mu         sync.Mutex
	settings   Settings
	jobs       *jobs.List
	ownJobs    bool
	claimMu    sync.Mutex
	claims     map[claimKey]chan struct{} // chapters being downloaded now
	ctx        context.Context
	stop       context.CancelFunc
	discovered map[string]cached
	sharedWin  bool
	bookMu     sync.Mutex // guards load-modify-save of series.json
}

type cached struct {
	s  *Series
	at time.Time
}

// NewService opens the library and starts the download worker.
func NewService(root string, o ServiceOptions) (*Service, error) {
	st, err := OpenStore(root)
	if err != nil {
		return nil, err
	}
	sites, err := LoadSites(filepath.Join(filepath.Dir(st.Root), "sites"))
	if err != nil {
		return nil, err
	}
	s := &Service{
		store: st, opts: o, settings: defaultSettings(),
		eng: &Engine{
			Sites:  sites,
			HTTP:   NewClient(2, 450*time.Millisecond),
			Images: NewClient(6, 120*time.Millisecond),
		},
		discovered: map[string]cached{},
	}
	s.loadSettings()
	if o.Browser != nil {
		s.win, s.sharedWin = o.Browser, true
		s.eng.Browser = o.Browser
	} else if !o.NoBrowser {
		if win, err := browser.New(browser.Options{
			DataPath: filepath.Join(filepath.Dir(st.Root), "SiteBrowser"),
			Title:    "InkShelfs — site browser (leave open while downloading)",
			OnStatus: func(m string) { s.status(m) },
		}); err == nil && win != nil {
			s.win = win
			s.eng.Browser = win
		}
	}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.migrate()
	s.startJobs()
	return s, nil
}

// Engine exposes the engine (for the command-line tool).
func (s *Service) Engine() *Engine { return s.eng }

// Store exposes the library.
func (s *Service) Store() *Store { return s.store }

// LibraryRoot is the library folder.
func (s *Service) LibraryRoot() string { return s.store.Root }

// SeriesDir is a series folder.
func (s *Service) SeriesDir(slug string) string { return s.store.Dir(slug) }

func (s *Service) emit(ev string, data any) {
	if s.opts.Emit != nil {
		s.opts.Emit(ev, data)
	}
}

func (s *Service) status(m string) {
	if s.opts.OnStatus != nil {
		s.opts.OnStatus(m)
	}
	s.emit("status", map[string]any{"message": m})
}

// Shutdown cancels work and closes the site browser.
func (s *Service) Shutdown() {
	s.stop()
	if s.ownJobs {
		s.jobs.Stop()
	}
	if s.win != nil && !s.sharedWin {
		s.win.Close()
	}
}

// ---- settings ----

func (s *Service) settingsPath() string {
	return filepath.Join(filepath.Dir(s.store.Root), "settings.json")
}

func (s *Service) loadSettings() {
	data, err := os.ReadFile(s.settingsPath())
	// Checking when the app opens is on for new installs only (see the
	// novel settings).
	if books, _ := s.store.List(); err == nil || len(books) > 0 {
		s.settings.CheckOnOpen = false
	}
	if err == nil {
		st := s.settings
		if json.Unmarshal(data, &st) == nil {
			s.settings = normSettings(st)
		}
	}
}

func normSettings(st Settings) Settings {
	st.ChapterWorkers = max(1, min(st.ChapterWorkers, 4))
	st.PageWorkers = max(1, min(st.PageWorkers, 8))
	switch st.ReadMode {
	case "strip", "rtl", "ltr", "spread":
	default:
		// "auto" (pages for Japanese manga) is gone: scrolling is the default.
		st.ReadMode = "strip"
	}
	return st
}

// GetSettings returns the current settings.
func (s *Service) GetSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SaveSettings stores new settings.
func (s *Service) SaveSettings(st Settings) (Settings, error) {
	st = normSettings(st)
	data, _ := json.MarshalIndent(st, "", "  ")
	if err := library.ReplaceFile(s.settingsPath(), data); err != nil {
		return s.GetSettings(), err
	}
	s.mu.Lock()
	s.settings = st
	s.mu.Unlock()
	return st, nil
}

// ---- sites ----

// SiteInfo describes a supported site for the UI.
type SiteInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Home    string `json:"home"`
	Status  string `json:"status"`
	Example string `json:"example"`
}

// Sites lists supported sites.
func (s *Service) Sites() []SiteInfo {
	var out []SiteInfo
	for _, p := range s.eng.Sites.Sites {
		out = append(out, SiteInfo{p.ID, p.Name, p.Type, p.Home, p.Status, p.Example})
	}
	return out
}

// OpenSiteBrowser shows the site window (to pass a check or browse).
func (s *Service) OpenSiteBrowser(u string) error {
	if s.win == nil {
		return errors.New("the site browser isn't available on this computer (Edge WebView2 is needed)")
	}
	if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		u = "https://" + u
	}
	return s.win.Show(u)
}

// ---- discovery and adding ----

// Discover reads a link (cached for 30 minutes so "Download" doesn't
// fetch everything twice).
func (s *Service) Discover(link string) (*Series, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 6*time.Minute)
	defer cancel()
	ser, err := s.eng.Discover(ctx, link, s.status)
	if err != nil {
		return nil, friendly(err)
	}
	s.mu.Lock()
	s.discovered[strings.TrimSpace(link)] = cached{ser, time.Now()}
	s.mu.Unlock()
	return ser, nil
}

// SeriesPreview is Discover plus whether the series is already saved.
type SeriesPreview struct {
	*Series
	ExistingSlug string `json:"existingSlug,omitempty"`
	Downloaded   int    `json:"downloaded"`
	// CheckURL is set, and nothing else, when the site wants the person to
	// verify first.
	CheckURL string `json:"checkUrl,omitempty"`
}

// Preview discovers a link for the add dialog.
func (s *Service) Preview(link string) (*SeriesPreview, error) {
	ser, err := s.Discover(link)
	var check *fetch.CheckError
	if errors.As(err, &check) {
		return &SeriesPreview{CheckURL: check.URL}, nil
	}
	if err != nil {
		return nil, err
	}
	pv := &SeriesPreview{Series: ser, ExistingSlug: s.store.FindByURL(ser.URL)}
	if pv.ExistingSlug != "" {
		if b, err := s.store.Load(pv.ExistingSlug); err == nil {
			pv.Downloaded, _, _, _ = b.Counts()
		}
	}
	return pv, nil
}

// CoverPreview returns a previewed series' cover as a data: URL. Many
// sites refuse cover images without their own Referer, so the window
// can't load them directly.
func (s *Service) CoverPreview(link string) string {
	s.mu.Lock()
	c, ok := s.discovered[strings.TrimSpace(link)]
	s.mu.Unlock()
	if !ok || c.s.Cover == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	data, ext, err := s.eng.FetchImage(ctx, s.eng.Sites.ByID(c.s.SiteID), c.s.Cover, c.s.URL)
	if err != nil || len(data) > 8<<20 {
		return ""
	}
	mime := map[string]string{".jpg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif"}[ext]
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// AddByURL adds (or extends) a series from a previewed link and queues
// chapters from..to (0 = all).
func (s *Service) AddByURL(link string, from, to int) (string, error) {
	s.mu.Lock()
	c, ok := s.discovered[strings.TrimSpace(link)]
	s.mu.Unlock()
	ser := c.s
	if !ok || time.Since(c.at) > 30*time.Minute {
		var err error
		if ser, err = s.Discover(link); err != nil {
			return "", err
		}
	}
	return s.AddSeries(ser, from, to)
}

// AddSeries stores a discovered series and queues a download of chapters
// from..to, as numbered in its list. New chapters are downloaded from then
// on too, unless the list's last ones were left out.
func (s *Service) AddSeries(ser *Series, from, to int) (string, error) {
	s.bookMu.Lock()
	slug := s.store.FindByURL(ser.URL)
	var b *Book
	if slug != "" {
		var err error
		if b, err = s.store.Load(slug); err != nil {
			s.bookMu.Unlock()
			return "", err
		}
	} else {
		slug = s.store.NewSlug(ser.Title)
		b = &Book{Slug: slug, AddedAt: time.Now(), NextKey: 1, Schema: Schema, Title: ser.Title, SiteName: ser.SiteName}
		b.KeepUp = s.GetSettings().AutoDownloadNew && (to <= 0 || to >= len(ser.Chapters))
	}
	if _, err := mergeChecked(b, ser); err != nil {
		s.bookMu.Unlock()
		return "", err
	}
	b.SiteID, b.SiteName, b.Type, b.URL = ser.SiteID, ser.SiteName, ser.Type, ser.URL
	ask := map[string]bool{}
	for i, r := range ser.Chapters {
		if i+1 >= from && (to <= 0 || i+1 <= to) {
			ask[chKey(r.URL, r.ID)] = true
		}
	}
	for i := range b.Chapters {
		if c := &b.Chapters[i]; c.State != StateOK && ask[chKey(c.URL, c.ID)] {
			c.Wanted = true
		}
	}
	b.CheckedAt = time.Now()
	err := s.store.Save(b)
	s.bookMu.Unlock()
	if err != nil {
		return "", err
	}
	s.emit("library", map[string]any{"slug": slug})
	if b.WantedCount() > 0 {
		s.addDownload(b, downloadArgs{}, true)
	}
	return slug, nil
}

// mergeChapters folds a fresh chapter list into a book, keeping everything
// about known chapters (by link) and their folders. Saved chapters the site
// no longer lists stay where they were. Returns the keys of new chapters.
func mergeChapters(b *Book, refs []ChapterRef) []int {
	byKey := map[string]*Chapter{}
	for i := range b.Chapters {
		c := &b.Chapters[i]
		byKey[chKey(c.URL, c.ID)] = c
	}
	if b.NextKey < 1 {
		b.NextKey = 1
		for _, c := range b.Chapters {
			b.NextKey = max(b.NextKey, c.Key+1)
		}
	}
	listed := map[string]bool{}
	for _, r := range refs {
		listed[chKey(r.URL, r.ID)] = true
	}
	// gone are saved chapters that aren't listed, by the listed one they
	// come after.
	gone := map[string][]Chapter{}
	after := ""
	for _, c := range b.Chapters {
		if k := chKey(c.URL, c.ID); listed[k] {
			after = k
		} else if c.State == StateOK {
			c.Removed, c.Wanted = true, false
			gone[after] = append(gone[after], c)
		}
	}
	used := map[string]bool{}
	out := append([]Chapter{}, gone[""]...)
	var added []int
	for _, r := range refs {
		k := chKey(r.URL, r.ID)
		if used[k] {
			continue
		}
		used[k] = true
		if old := byKey[k]; old != nil {
			c := *old
			c.Title, c.URL, c.ID, c.Removed = r.Title, r.URL, r.ID, false
			out = append(append(out, c), gone[k]...)
			continue
		}
		out = append(out, Chapter{Key: b.NextKey, Title: r.Title, URL: r.URL, ID: r.ID})
		added = append(added, b.NextKey)
		b.NextKey++
	}
	for i := range out {
		out[i].Number = i + 1
	}
	b.Chapters = out
	return added
}

func chKey(u, id string) string {
	if id != "" {
		return "id:" + id
	}
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return strings.TrimPrefix(p.Host, "www.") + strings.TrimRight(p.Path, "/") + "?" + p.RawQuery
}

func countRemoved(b *Book) int {
	n := 0
	for _, c := range b.Chapters {
		if c.Removed {
			n++
		}
	}
	return n
}

// update loads a series, lets f change it and saves it, with no other
// change in between. Returning an error from f saves nothing.
func (s *Service) update(slug string, f func(*Book) error) (*Book, error) {
	s.bookMu.Lock()
	defer s.bookMu.Unlock()
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	if err := f(b); err != nil {
		return nil, err
	}
	return b, s.store.Save(b)
}

// ---- library API for the UI ----

// LibraryItem is one card on the library screen.
type LibraryItem struct {
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Type        string    `json:"type"`
	SiteName    string    `json:"siteName"`
	URL         string    `json:"url"`
	Cover       string    `json:"cover"`
	Total       int       `json:"total"`
	Downloaded  int       `json:"downloaded"`
	Failed      int       `json:"failed"`
	Bytes       int64     `json:"bytes"`
	ReadNumber  int       `json:"readNumber"`
	ReadKey     int       `json:"readKey"`
	FirstKey    int       `json:"firstKey"` // first saved chapter (0 = none)
	NewChapters int       `json:"newChapters"`
	NewFirst    int       `json:"newFirst,omitempty"` // the numbers they run from and to
	NewLast     int       `json:"newLast,omitempty"`
	NewSaved    int       `json:"newSaved"`
	NewGet      int       `json:"newGet"`  // how many of them can be downloaded now
	Waiting     int       `json:"waiting"` // chapters waiting to download
	KeepUp      bool      `json:"keepUp"`
	ReadCount   int       `json:"readCount"`
	Finished    bool      `json:"finished"`
	NextKey     int       `json:"nextKey,omitempty"` // what to read next
	Back        *Place    `json:"back,omitempty"`
	BackNumber  int       `json:"backNumber,omitempty"`
	Status      string    `json:"status"`
	Description string    `json:"description,omitempty"` // shown on the series page at once
	AddedAt     time.Time `json:"addedAt"`
	ReadAt      time.Time `json:"readAt,omitzero"`
}

// Library lists saved series.
func (s *Service) Library() ([]LibraryItem, error) {
	books, err := s.store.List()
	if err != nil {
		return nil, err
	}
	out := []LibraryItem{}
	for _, b := range books {
		ok, failed, _, bytes := b.Counts()
		it := LibraryItem{Slug: b.Slug, Title: b.Title, Type: b.Type, SiteName: b.SiteName, URL: b.URL,
			Total: len(b.Chapters) - countRemoved(b), Downloaded: ok, Failed: failed, Bytes: bytes,
			ReadKey: b.ReadKey, NewChapters: b.NewCount(), Status: b.Status, Description: b.Description, Waiting: b.WantedCount(), KeepUp: b.KeepUp, Back: b.Back, AddedAt: b.AddedAt, ReadAt: b.ReadAt}
		it.Cover = s.coverPath(b)
		for _, c := range b.Chapters {
			if c.State == StateOK {
				it.FirstKey = c.Key
				break
			}
		}
		if c := b.ByKey(b.ReadKey); c != nil {
			it.ReadNumber = c.Number
		}
		if b.Back != nil {
			if c := b.ByKey(b.Back.Key); c != nil {
				it.BackNumber = c.Number
			}
		}
		first := 0
		for _, c := range b.Chapters {
			if c.New {
				if it.NewFirst == 0 {
					it.NewFirst = c.Number
				}
				it.NewLast = c.Number
				if c.State == StateOK {
					it.NewSaved++
				} else if !c.Wanted && !c.Removed {
					it.NewGet++
				}
			}
			if c.Read {
				it.ReadCount++
				continue
			}
			if first == 0 {
				first = c.Key
			}
			if it.NextKey == 0 && c.Number >= it.ReadNumber {
				it.NextKey = c.Key
			}
		}
		if it.NextKey == 0 {
			it.NextKey = first
		}
		it.Finished = len(b.Chapters) > 0 && it.ReadCount == len(b.Chapters)
		out = append(out, it)
	}
	return out, nil
}

// coverPath is the cover's reader link; when the site wouldn't give the
// cover, the first saved page stands in for it.
func (s *Service) coverPath(b *Book) string {
	if b.CoverFile != "" {
		return FilePrefix + b.Slug + "/" + b.CoverFile
	}
	for _, c := range b.Chapters {
		if c.State == StateOK {
			if files, _ := s.store.PageFiles(b.Slug, c.Key); len(files) > 0 {
				return fmt.Sprintf(FilePrefix+"%s/ch/%05d/%s", b.Slug, c.Key, files[0])
			}
		}
	}
	return ""
}

// SeriesDetail is a series plus UI extras.
type SeriesDetail struct {
	*Book
	Cover    string `json:"cover"`
	Folder   string `json:"folder"`
	ReadMode string `json:"effectiveReadMode"`
}

// Series returns one series for the detail screen.
func (s *Service) Series(slug string) (*SeriesDetail, error) {
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	d := &SeriesDetail{Book: b, Folder: s.store.Dir(slug), ReadMode: s.readMode(b)}
	d.Cover = s.coverPath(b)
	return d, nil
}

func (s *Service) readMode(b *Book) string {
	if b.ReadMode != "" {
		return b.ReadMode
	}
	if m := s.GetSettings().ReadMode; m != "" && m != "auto" {
		return m
	}
	// Scrolling down a long strip is the default for every kind; pages
	// (right-to-left or left-to-right) are a choice in the reader.
	return "strip"
}

// ChapterView is what the reader needs for one chapter.
type ChapterView struct {
	Slug      string   `json:"slug"`
	Series    string   `json:"series"`
	Key       int      `json:"key"`
	Number    int      `json:"number"`
	Total     int      `json:"total"`
	Title     string   `json:"title"`
	Pages     []string `json:"pages"` // "" for one that's missing
	Dims      [][2]int `json:"dims"`  // width, height of each page (0,0 if unknown)
	PrevKey   int      `json:"prevKey"`
	NextKey   int      `json:"nextKey"`
	NextSaved bool     `json:"nextSaved"`
	ReadMode  string   `json:"readMode"`
	ReadPage  int      `json:"readPage"`
	Source    string   `json:"source"`
	Read      bool     `json:"read"`
}

// Chapter returns a saved chapter's page links for the reader.
func (s *Service) Chapter(slug string, key int) (*ChapterView, error) {
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	idx := -1
	for i, c := range b.Chapters {
		if c.Key == key {
			idx = i
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("that chapter isn't in this series")
	}
	if b.Chapters[idx].State == StateOK && s.lostPages(slug, key) {
		if b, err = s.markLost(slug, key); err != nil {
			return nil, err
		}
		if idx >= len(b.Chapters) || b.Chapters[idx].Key != key {
			return nil, errors.New("that chapter has just moved. Open it again")
		}
	}
	c := b.Chapters[idx]
	v := &ChapterView{Slug: slug, Series: b.Title, Key: key, Number: c.Number, Total: len(b.Chapters), Title: c.Title,
		Pages: []string{}, ReadMode: s.readMode(b), Source: c.URL, Read: c.Read}
	if c.State == StateOK {
		files, _ := s.store.PageFiles(slug, key)
		for _, f := range inPlace(files, c.Pages) {
			if f == "" {
				v.Pages, v.Dims = append(v.Pages, ""), append(v.Dims, [2]int{})
				continue
			}
			v.Pages = append(v.Pages, fmt.Sprintf(FilePrefix+"%s/ch/%05d/%s", slug, key, f))
			w, h := imageSize(filepath.Join(s.store.ChapterDir(slug, key), f))
			v.Dims = append(v.Dims, [2]int{w, h})
		}
	}
	if idx > 0 {
		v.PrevKey = b.Chapters[idx-1].Key
	}
	if idx+1 < len(b.Chapters) {
		v.NextKey = b.Chapters[idx+1].Key
		v.NextSaved = b.Chapters[idx+1].State == StateOK
	}
	if b.ReadKey == key {
		v.ReadPage = b.ReadPage
	} else if b.Back != nil && b.Back.Key == key {
		v.ReadPage = b.Back.Page // back to the page that was left
	}
	return v, nil
}

// SetReadMode sets a series' reading mode ("" = default).
func (s *Service) SetReadMode(slug, mode string) error {
	switch mode {
	case "", "strip", "rtl", "ltr", "spread":
	default:
		return fmt.Errorf("unknown reading mode %q", mode)
	}
	_, err := s.update(slug, func(b *Book) error { b.ReadMode = mode; return nil })
	return err
}

// DeleteSeries stops a series' jobs, then removes it and its files.
func (s *Service) DeleteSeries(slug string) error {
	s.jobs.Drop(Media, slug)
	s.bookMu.Lock()
	err := s.store.Delete(slug)
	s.bookMu.Unlock()
	s.emit("library", map[string]any{"slug": slug, "deleted": true})
	return err
}

// FreeChapters deletes saved pages of chapters from..to to free space; the
// chapters stay in the list and can be downloaded again.
func (s *Service) FreeChapters(slug string, from, to int) (int64, error) {
	return s.free(slug, func(c *Chapter) bool { return c.Number >= from && (to <= 0 || c.Number <= to) })
}

// FreeKeys deletes the saved pages of these chapters; they stay listed.
func (s *Service) FreeKeys(slug string, keys []int) (int64, error) {
	ask := map[int]bool{}
	for _, k := range keys {
		ask[k] = true
	}
	return s.free(slug, func(c *Chapter) bool { return ask[c.Key] })
}

// free deletes the saved pages of the chapters pick chooses. They become
// not saved, and nothing downloads them again until they're asked for.
func (s *Service) free(slug string, pick func(c *Chapter) bool) (int64, error) {
	var freed int64
	_, err := s.update(slug, func(b *Book) error {
		for i := range b.Chapters {
			c := &b.Chapters[i]
			if c.State != StateOK || !pick(c) {
				continue
			}
			if os.RemoveAll(s.store.ChapterDir(slug, c.Key)) == nil {
				freed += c.Bytes
				c.State, c.Pages, c.Bytes, c.Wanted = StatePending, 0, 0, false
			}
		}
		return nil
	})
	s.emit("library", map[string]any{"slug": slug})
	return freed, err
}

// ExportCBZ writes a series' downloaded chapters to one CBZ file.
func (s *Service) ExportCBZ(slug, dest string) (*ExportResult, error) {
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	return WriteCBZ(s.store, b, dest, 0, 0)
}

// friendly rewrites low-level errors into sentences.
func friendly(err error) error {
	if err == nil {
		return nil
	}
	var he *fetch.HTTPError
	switch {
	case errors.Is(err, fetch.ErrOffline):
		return errors.New("You're offline. Check your internet connection, then try again.")
	case fetch.IsDiskFull(err):
		return errors.New("Storage is full. Free up some space, then try again.")
	case errors.Is(err, fetch.ErrBlocked):
		return errors.New("the site refused the request. Open it in your browser to check it works, then try again")
	case errors.As(err, &he) && he.Status == 404:
		return fmt.Errorf("the site says this page doesn't exist (404). It may have moved: %s", shortURL(he.URL))
	case errors.As(err, &he) && (he.Status == 403 || he.Status == 401):
		return fmt.Errorf("the site refused the request (%d). Try again later", he.Status)
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the site took too long to answer. Try again later")
	}
	msg := err.Error()
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "dial tcp") {
		return errors.New("couldn't reach the site. Check your internet connection")
	}
	return err
}

// Recognises reports whether a link belongs to a supported manga site
// (no network), so a shared Add box can send it to the right engine.
func (s *Service) Recognises(link string) bool {
	_, err := s.eng.Sites.Match(link)
	return err == nil
}
