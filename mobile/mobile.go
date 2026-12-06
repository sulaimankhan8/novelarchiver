// Package mobile is the gomobile entry point for the Android app. It wraps
// the same internal/service used by the desktop app, so phones and PCs run
// identical discovery, cleaning, storage and download code.
//
// Build: gomobile bind -target=android -androidapi 24 -javapkg com.novelarchiver.core -o android/app/libs/core.aar ./mobile
package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/manga"
	"novelarchiver/internal/reader"
	"novelarchiver/internal/service"
)

// Events receives UI events as (name, JSON payload); Java forwards them to
// the WebView's event bus.
type Events interface {
	Emit(event string, payloadJSON string)
}

// BrowserDriver is implemented in Java on top of an Android WebView.
// See internal/browser.Driver for the contract.
type BrowserDriver interface {
	Load(url string) (string, error)
	Current() string
	Fetch(url string) (string, error)
	Capture() (string, error)
	Show(visible bool)
	Visible() bool
}

// Core is one app instance: the novel service and, beside it, the manga
// service (nil if its library couldn't open).
type Core struct {
	svc        *service.Service
	reader     *reader.Handler
	manga      *manga.Service
	mangaFiles *manga.Handler
	startOnce  sync.Once
	listen     *listen.Service // nil when this build or device has no voice

	prepareMu     sync.Mutex
	prepareCancel func() // stops Listen.Prepare (Android's job ended)
}

// New opens (or creates) the library in libraryDir. driver may be nil.
func New(libraryDir string, events Events, driver BrowserDriver) (*Core, error) {
	svc := service.New(libraryDir)
	emit := func(event string, data any) {
		if events == nil {
			return
		}
		b, err := json.Marshal(data)
		if err != nil {
			b = []byte(`{}`)
		}
		events.Emit(event, string(b))
	}
	svc.Emit = emit
	if svc.Store() == nil {
		return nil, errors.New("could not open the library folder")
	}
	// One site window for novels and manga: a check passed once counts for both.
	var site *browser.Driven
	if driver != nil {
		site = browser.NewDriven(driver, browser.Options{
			OnStatus: func(msg string) { emit("status", map[string]any{"message": msg}) },
		})
		svc.SetBrowser(site)
	}
	c := &Core{svc: svc, reader: &reader.Handler{Store: svc.Store(), Translate: svc.TranslateChapter, Paused: svc.TranslatePause}}
	c.startListen(libraryDir, emit)

	mopts := manga.ServiceOptions{
		NoBrowser: site == nil,
		Emit:      func(ev string, data any) { emit("manga:"+ev, data) },
		Jobs:      svc.Jobs(),
	}
	if site != nil {
		mopts.Browser = site
	}
	if m, err := manga.NewService(mangaRoot(svc.LibraryRoot()), mopts); err == nil {
		c.manga = m
		c.mangaFiles = &manga.Handler{Store: m.Store()}
		svc.SetManga(m)
	}
	return c, nil
}

// Start lets jobs run: what was left from last time carries on, and the
// checks at app start are made. The shell calls it when a screen opens
// (not when it only prepares audio), after SetNetwork, so nothing uses
// mobile data before "Only on Wi-Fi" is known. Calling it again does
// nothing.
func (c *Core) Start() {
	// The app's screen is open, so the site window is back: downloads that
	// waited for it carry on. (CoreHost calls Start each time one opens.)
	c.svc.WindowBack()
	c.startOnce.Do(func() {
		if c.manga != nil {
			c.manga.AddLeftovers()
		}
		c.svc.StartJobs()
		if c.svc.GetSettings().UpdateOnOpen {
			time.AfterFunc(3*time.Second, func() { _, _ = c.svc.UpdateAll(true) })
		}
		if c.manga != nil && c.manga.GetSettings().CheckOnOpen {
			time.AfterFunc(4*time.Second, func() { c.manga.CheckAll(true) })
		}
	})
}

// Network is implemented in Java: Unmetered is true on Wi-Fi/Ethernet, and
// Connected while the phone has a network that reaches the internet.
type Network interface {
	Unmetered() bool
	Connected() bool
}

// SetNetwork lets "only on Wi-Fi" pause downloads on mobile data, and lets
// downloads see at once that the connection went (they wait for it).
func (c *Core) SetNetwork(n Network) {
	if n == nil {
		c.svc.NetworkOK = nil
		c.svc.SetConnected(nil)
		return
	}
	c.svc.NetworkOK = n.Unmetered
	c.svc.SetConnected(n.Connected)
}

// NotifyEnabled says whether the user wants system notifications.
func (c *Core) NotifyEnabled() bool { return c.svc.GetSettings().Notify }

// Backup writes a backup to a zip in dir (the Android shell then copies it
// to Downloads) and returns the BackupInfo as JSON. optionsJSON is a
// service.BackupOptions.
func (c *Core) Backup(dir string, optionsJSON string) (string, error) {
	var o service.BackupOptions
	if err := json.Unmarshal([]byte(optionsJSON), &o); err != nil {
		return "", err
	}
	res, err := c.svc.Backup(filepath.Join(dir, service.BackupFileName()), o)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	return string(b), err
}

// Call invokes a service method by name with a JSON array of arguments and
// returns the JSON result. The method names match the desktop bindings
// (window.go.main.App.*), so the shared frontend works unchanged.
func (c *Core) Call(method string, argsJSON string) (string, error) {
	var args []json.RawMessage
	if strings.TrimSpace(argsJSON) != "" {
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return "", fmt.Errorf("bad arguments for %s: %w", method, err)
		}
	}
	str := func(i int) string {
		var s string
		if i < len(args) {
			_ = json.Unmarshal(args[i], &s)
		}
		return s
	}
	num := func(i int) int {
		var n int
		if i < len(args) {
			_ = json.Unmarshal(args[i], &n)
		}
		return n
	}
	flag := func(i int) bool {
		var v bool
		if i < len(args) {
			_ = json.Unmarshal(args[i], &v)
		}
		return v
	}
	if out, err, ok := c.callListen(method, str, num); ok {
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	if out, err, ok := c.callManga(method, args); ok {
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	var out any
	var err error
	switch method {
	case "NovelSites":
		out = c.svc.Sites()
	case "GetNovels":
		out, err = c.svc.GetNovels()
	case "GetNovel":
		out, err = c.svc.GetNovel(str(0))
	case "GetSystemStats":
		out, err = c.svc.GetSystemStats()
	case "DiscoverNovel":
		out, err = c.svc.DiscoverNovel(str(0))
	case "StartScrape":
		var o service.ScrapeOptions
		if len(args) > 0 {
			if err := json.Unmarshal(args[0], &o); err != nil {
				return "", err
			}
		}
		out, err = c.svc.StartScrape(o)
	case "AuditNovel":
		out, err = c.svc.AuditNovel(str(0))
	case "DeleteNovel":
		out, err = c.svc.DeleteNovel(str(0))
	case "DeleteImages":
		out, err = c.svc.DeleteImages(str(0))
	case "DeleteChapters":
		out, err = c.svc.DeleteChapters(str(0), num(1), num(2))
	case "Verify":
		out, err = c.svc.Verify(str(0))
	case "CancelVerify":
		c.svc.CancelVerify()
	case "DownloadChapters":
		var p service.DownloadPick
		if len(args) > 1 {
			if err := json.Unmarshal(args[1], &p); err != nil {
				return "", err
			}
		}
		out, err = c.svc.DownloadChapters(str(0), p)
	case "OpenChapter":
		out, err = c.svc.OpenChapter(str(0), num(1), flag(2))
	case "CheckEdits":
		out, err = c.svc.CheckEdits(str(0), num(1))
	case "SetKeepUp":
		err = c.svc.SetKeepUp(str(0), flag(1))
	case "ClearNew":
		err = c.svc.ClearNew(str(0))
	case "MarkRead":
		err = c.svc.MarkRead(str(0), num(1), num(2), flag(3))
	case "GoBack":
		out, err = c.svc.GoBack(str(0))
	case "DropBack":
		err = c.svc.DropBack(str(0))
	case "PreviewSiteChange":
		out, err = c.svc.PreviewSiteChange(str(0), str(1))
	case "ChangeSite":
		out, err = c.svc.ChangeSite(str(0), str(1))
	case "ChangeSiteBack":
		err = c.svc.ChangeSiteBack(str(0))
	case "OpenSiteBrowser":
		err = c.svc.OpenSiteBrowser(str(0))
	case "SearchNovels":
		out, err = c.svc.SearchNovels(str(0), str(1))
	case "CountChapters":
		out, err = c.svc.CountChapters(str(0))
	case "GetJobs":
		out = c.svc.GetJobs()
	case "JobAction":
		err = c.svc.JobAction(str(0), num(1))
	case "GetSettings":
		out = c.svc.GetSettings()
	case "SaveSettings":
		var st service.Settings
		if len(args) > 0 {
			if err := json.Unmarshal(args[0], &st); err != nil {
				return "", err
			}
		}
		out, err = c.svc.SaveSettings(st)
		if err == nil {
			c.applyListen(out.(service.Settings))
		}
	case "UpdateNovel":
		out, err = c.svc.UpdateNovel(str(0))
	case "RetryMissing":
		out, err = c.svc.RetryMissing(str(0))
	case "TranslateNovel":
		out, err = c.svc.TranslateNovel(str(0))
	case "CatchUp":
		out, err = c.svc.CatchUp()
	case "RedownloadNovel":
		out, err = c.svc.RedownloadNovel(str(0))
	case "SetReading":
		err = c.svc.SetReading(str(0), num(1))
	case "InspectBackup":
		out, err = c.svc.InspectBackup(str(0))
	case "RestoreBackup":
		var o service.RestoreOptions
		if len(args) > 1 {
			if err := json.Unmarshal(args[1], &o); err != nil {
				return "", err
			}
		}
		out, err = c.svc.Restore(str(0), o)
	case "GetBackupSizes":
		out, err = c.svc.GetBackupSizes()
	case "StopBackup":
		c.svc.StopBackup()
	case "Platform":
		out = "android"
	case "ShowNovelFolder", "ShowFileInFolder", "OpenLibraryFolder":
		// No file manager to open on Android; the UI hides these.
	default:
		return "", fmt.Errorf("unknown method %q", method)
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Response is a reader page or library file.
type Response struct {
	Status   int
	MimeType string
	Body     []byte
}

// Serve renders /library/... paths (contents page, chapters, cover, images)
// and /mangalib/... (manga covers and pages) for the WebView's request
// interceptor.
func (c *Core) Serve(path string) *Response {
	if r, ok := c.serveManga(path); ok {
		return r
	}
	rec := httptest.NewRecorder()
	c.reader.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	mime := rec.Header().Get("Content-Type")
	if i := strings.Index(mime, ";"); i >= 0 {
		mime = mime[:i]
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	return &Response{Status: rec.Code, MimeType: mime, Body: rec.Body.Bytes()}
}

// ExportEPUB writes a novel's downloaded chapters as an EPUB into dir and
// returns {"path","fileName","chapters","images","sizeMb"} as JSON. The
// Android shell then copies it to the phone's Downloads folder.
func (c *Core) ExportEPUB(slug string, dir string) (string, error) {
	res, err := c.svc.ExportEPUB(slug, filepath.Join(dir, c.svc.EPUBFileName(slug)), 0, 0)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	return string(b), err
}

// LibraryPath is the absolute library folder.
func (c *Core) LibraryPath() string { return c.svc.LibraryRoot() }

// Shutdown stops the jobs (manga's too, so before manga itself). They carry
// on the next time the app is opened.
func (c *Core) Shutdown() {
	if c.listen != nil {
		c.listen.Close()
	}
	c.svc.Shutdown()
	if c.manga != nil {
		c.manga.Shutdown()
	}
}
