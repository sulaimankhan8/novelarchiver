package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/service"
)

// App is bound to the frontend (window.go.main.App.*). All behaviour lives
// in internal/service, shared with the Android app; this adds the Wails
// event bus, the WebView2 site browser and desktop-only helpers.
type App struct {
	svc    *service.Service
	manga  *MangaApp
	ctx    context.Context
	listen *listen.Service // nil when the library couldn't be opened

	closing *closing
}

// NewApp opens the library in %AppData% and attaches the site browser.
func NewApp() *App {
	a := &App{svc: service.New(library.DefaultRoot()), closing: newClosing()}
	a.svc.Emit = func(event string, data any) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, event, data)
		}
	}
	if root := a.svc.LibraryRoot(); root != "" {
		// Cookies live next to the library so a passed human check is remembered.
		if win, err := browser.New(browser.Options{
			DataPath: filepath.Join(filepath.Dir(root), "SiteBrowser"),
			Title:    "InkShelfs — site browser (leave open while downloading)",
			OnStatus: func(msg string) { a.svc.Emit("status", map[string]any{"message": msg}) },
		}); err == nil && win != nil {
			a.svc.SetBrowser(win)
			a.manga = newMangaApp(win, a.svc.Jobs())
		}
	}
	if a.manga == nil {
		a.manga = newMangaApp(nil, a.svc.Jobs())
	}
	if a.manga.svc != nil {
		a.svc.SetManga(a.manga.svc)
	}
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.manga.startup(ctx)
	_ = runtime.InitializeNotifications(ctx)
	a.svc.StartJobs()
	if a.svc.GetSettings().UpdateOnOpen {
		go func() {
			time.Sleep(3 * time.Second) // let the window show first
			_, _ = a.svc.UpdateAll(true)
		}()
	}
}

// closing is how the new screens ask before the window closes. They say
// they can, and then that they're asking. If they don't (the page has
// stopped, say), Windows asks instead, so the app can always be closed.
type closing struct {
	can, yes atomic.Bool
	asking   chan struct{}
	one      atomic.Bool // the page is being asked to ask, or Windows is asking
}

func newClosing() *closing { return &closing{asking: make(chan struct{}, 1)} }

// closeWait is how long the page has to start asking. The page is told when
// it was asked, so if it was stopped it doesn't ask after Windows has
// (desk.js).
const closeWait = 2 * time.Second

// AskBeforeClosing says the page can ask before the window closes.
func (a *App) AskBeforeClosing() { a.closing.can.Store(true) }

// ClosingShown says the page is asking now.
func (a *App) ClosingShown() {
	select {
	case a.closing.asking <- struct{}{}:
	default:
	}
}

// CloseApp closes the window: "Pause and close".
func (a *App) CloseApp() {
	a.closing.yes.Store(true)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// shown asks the page to ask, and reports whether it did.
func (c *closing) shown(tell func(), wait time.Duration) bool {
	select {
	case <-c.asking: // left from before
	default:
	}
	tell()
	select {
	case <-c.asking:
		return true
	case <-time.After(wait):
		return false
	}
}

// once runs ask in the background, unless it's still running. So closing
// again while Windows is asking doesn't make the page ask as well.
func (c *closing) once(ask func()) {
	if !c.one.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.one.Store(false)
		ask()
	}()
}

// beforeClose asks before closing the window while something is running.
// Returning true keeps it open.
func (a *App) beforeClose(ctx context.Context) bool {
	if a.closing.yes.Load() || !a.busy() {
		return false
	}
	if !a.closing.can.Load() {
		return !a.askToClose(ctx)
	}
	a.closing.once(func() {
		if !a.closing.shown(func() { runtime.EventsEmit(ctx, "closing", time.Now().UnixMilli()) }, closeWait) && a.askToClose(ctx) {
			a.CloseApp()
		}
	})
	return true
}

// busy reports whether a job is running.
func (a *App) busy() bool {
	for _, j := range a.svc.GetJobs().Jobs {
		if j.State == jobs.Running {
			return true
		}
	}
	return false
}

// askToClose asks with Windows' own message, and reports a yes.
func (a *App) askToClose(ctx context.Context) bool {
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type: runtime.QuestionDialog,
		// It takes the focus, so a key meant for something else mustn't close the app.
		DefaultButton: "No",

		Title:   "Pause and close?",
		Message: "InkShelfs is still working. If you close it now, everything saved so far is kept, and the rest carries on the next time you open it.\n\nPause and close?",
	})
	return err != nil || answer == "Yes"
}

func (a *App) shutdown(ctx context.Context) {
	a.svc.Shutdown() // stops the jobs, manga's too
	a.manga.shutdown()
	runtime.CleanupNotifications(ctx)
}

// OpenLibraryFolder shows the library folder in Explorer.
func (a *App) OpenLibraryFolder() {
	if a.ctx != nil && a.svc.LibraryRoot() != "" {
		runtime.BrowserOpenURL(a.ctx, "file:///"+filepath.ToSlash(a.svc.LibraryRoot()))
	}
}

// OpenExternalURL opens a link in the system browser.
func (a *App) OpenExternalURL(url string) {
	if a.ctx != nil && (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) {
		runtime.BrowserOpenURL(a.ctx, url)
	}
}
