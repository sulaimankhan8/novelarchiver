// Package service is the platform-neutral application layer shared by the
// desktop (Wails) app and the Android app: library queries, discovery,
// download jobs and storage actions. Platforms supply an event sink and,
// optionally, a site browser.
package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/browser"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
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
	connected func() bool // SetConnected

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
// SetConnected lets the platform say whether there is a connection (Android
// knows the moment Wi-Fi or mobile data goes). Without it the app asks DNS,
// which a phone can answer from its cache while the connection is dead.
func (a *Service) SetConnected(f func() bool) {
	a.mu.Lock()
	a.connected = f
	a.mu.Unlock()
}

func (a *Service) online() bool {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if connected != nil {
		return connected()
	}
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
