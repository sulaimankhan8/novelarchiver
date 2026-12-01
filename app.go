package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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

// ---- Methods exposed to the frontend (delegating to the shared service) ----

func (a *App) GetNovels() ([]service.NovelItem, error)            { return a.svc.GetNovels() }
func (a *App) GetNovel(slug string) (*service.NovelDetail, error) { return a.svc.GetNovel(slug) }
func (a *App) GetSystemStats() (*service.SystemStats, error)      { return a.svc.GetSystemStats() }
func (a *App) DiscoverNovel(url string) (*service.DiscoverResult, error) {
	return a.svc.DiscoverNovel(url)
}
func (a *App) StartScrape(o service.ScrapeOptions) (map[string]any, error) {
	return a.svc.StartScrape(o)
}
func (a *App) AuditNovel(slug string) (map[string]any, error)   { return a.svc.AuditNovel(slug) }
func (a *App) DeleteNovel(slug string) (map[string]any, error)  { return a.svc.DeleteNovel(slug) }
func (a *App) DeleteImages(slug string) (map[string]any, error) { return a.svc.DeleteImages(slug) }
func (a *App) DeleteChapters(slug string, from, to int) (map[string]any, error) {
	return a.svc.DeleteChapters(slug, from, to)
}
func (a *App) OpenSiteBrowser(url string) error { return a.svc.OpenSiteBrowser(url) }

// Verify opens the site window for the person to complete a site's check,
// and waits. False means the window was closed first.
func (a *App) Verify(url string) (bool, error) { return a.svc.Verify(url) }
func (a *App) CancelVerify()                   { a.svc.CancelVerify() }

// ---- Chapters and reading ----

func (a *App) DownloadChapters(slug string, p service.DownloadPick) (map[string]any, error) {
	return a.svc.DownloadChapters(slug, p)
}
func (a *App) OpenChapter(slug string, number int, mobile bool) (map[string]any, error) {
	return a.svc.OpenChapter(slug, number, mobile)
}
func (a *App) CheckEdits(slug string, last int) (map[string]any, error) {
	return a.svc.CheckEdits(slug, last)
}
func (a *App) SetKeepUp(slug string, on bool) error { return a.svc.SetKeepUp(slug, on) }
func (a *App) ClearNew(slug string) error           { return a.svc.ClearNew(slug) }
func (a *App) MarkRead(slug string, from, to int, read bool) error {
	return a.svc.MarkRead(slug, from, to, read)
}
func (a *App) GoBack(slug string) (int, error) { return a.svc.GoBack(slug) }
func (a *App) DropBack(slug string) error      { return a.svc.DropBack(slug) }

// ---- Changing a novel's site ----

func (a *App) PreviewSiteChange(slug, link string) (*service.SiteChange, error) {
	return a.svc.PreviewSiteChange(slug, link)
}
func (a *App) ChangeSite(slug, link string) (*service.SiteChange, error) {
	return a.svc.ChangeSite(slug, link)
}
func (a *App) ChangeSiteBack(slug string) error { return a.svc.ChangeSiteBack(slug) }

// SearchNovels searches one stage's sites ("quick", "browser", "optin") by
// title and returns every site's results so far, grouped.
func (a *App) SearchNovels(query, stage string) (*service.SearchResult, error) {
	return a.svc.SearchNovels(query, stage)
}

// CountChapters reads one search result's full chapter list.
func (a *App) CountChapters(url string) (*service.ChapterCount, error) {
	return a.svc.CountChapters(url)
}

// ExportEPUB asks where to save, then writes the novel as an EPUB.
// Returns nil (no error) if the user cancels the dialog.
func (a *App) ExportEPUB(slug string) (*service.ExportResult, error) {
	if a.ctx == nil {
		return nil, errors.New("app not ready")
	}
	home, _ := os.UserHomeDir()
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Save EPUB",
		DefaultDirectory: filepath.Join(home, "Downloads"),
		DefaultFilename:  a.svc.EPUBFileName(slug),
		Filters:          []runtime.FileFilter{{DisplayName: "EPUB e-book (*.epub)", Pattern: "*.epub"}},
	})
	if err != nil || dest == "" {
		return nil, err
	}
	if filepath.Ext(dest) == "" {
		dest += ".epub"
	}
	return a.svc.ExportEPUB(slug, dest, 0, 0)
}

// ---- Queue, settings, reading place ----

// GetJobs is the list of work for novels and manga; changes arrive as
// "jobs" events. JobAction is what its buttons do.
func (a *App) GetJobs() jobs.Snapshot                { return a.svc.GetJobs() }
func (a *App) JobAction(action string, id int) error { return a.svc.JobAction(action, id) }

func (a *App) GetSettings() service.Settings { return a.svc.GetSettings() }
func (a *App) SaveSettings(s service.Settings) (service.Settings, error) {
	saved, err := a.svc.SaveSettings(s)
	if err == nil {
		a.applyListenSettings(saved)
	}
	return saved, err
}

// ---- Listen mode: the audio cache ----

func (a *App) applyListenSettings(s service.Settings) {
	if a.listen != nil {
		ch, bytes := s.ListenLimits()
		a.listen.SetLimits(listen.Limits{Chapters: ch, Bytes: bytes})
		a.listen.SetRoles(listen.Roles{Narrator: s.ListenNarrator, System: s.ListenSystem})
		a.listen.SetPauses(listen.PauseFactor(s.ListenPauses))
		a.listen.SetPolicy(listen.Policy{Boxes: s.ListenBoxes, Notes: s.ListenNotes, Chime: s.ListenChime})
		a.listen.SetCastMode(s.ListenCast)
		a.listen.SetSystemSound(s.ListenSound)
	}
}

// GetVoices reports the voice pack (downloaded or not) and its voices.
func (a *App) GetVoices() (listen.PackStatus, error) {
	if a.listen == nil {
		return listen.PackStatus{}, errors.New("listening isn't available")
	}
	return a.listen.PackStatus(), nil
}

// DownloadVoices starts downloading the voice; progress arrives as
// "voicepack" events.
func (a *App) DownloadVoices() error {
	if a.listen == nil {
		return errors.New("listening isn't available")
	}
	a.listen.DownloadPack()
	return nil
}

// CancelVoiceDownload stops the download (it resumes next time).
func (a *App) CancelVoiceDownload() {
	if a.listen != nil {
		a.listen.CancelPackDownload()
	}
}

// GetPronunciations lists a novel's pronunciation entries and names to review.
func (a *App) GetPronunciations(slug string) (listen.Pronunciations, error) {
	if a.listen == nil {
		return listen.Pronunciations{}, errors.New("listening isn't available")
	}
	return a.listen.GetPronunciations(slug)
}

// SavePronunciation sets how a term is said in a novel ("" respelling removes it).
func (a *App) SavePronunciation(slug, term, respell string) (listen.Pronunciations, error) {
	if a.listen == nil {
		return listen.Pronunciations{}, errors.New("listening isn't available")
	}
	return a.listen.SavePronunciation(slug, term, respell)
}

// GetOffline reports a novel's chapters prepared for offline listening.
func (a *App) GetOffline(slug string) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.OfflineStatus(slug)
}

// PrepareOffline queues the next chapters of a novel for offline listening.
func (a *App) PrepareOffline(slug string, count int) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.PrepareOffline(slug, count)
}

// RemoveOffline releases a novel's offline chapters to the normal cache.
func (a *App) RemoveOffline(slug string) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.RemoveOffline(slug)
}

// ClearBookAudio deletes one novel's listening audio.
func (a *App) ClearBookAudio(slug string) (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.ClearBookAudio(slug), nil
}

// GetCast lists who speaks in a novel and the voices they can have.
func (a *App) GetCast(slug string) (listen.Cast, error) {
	if a.listen == nil {
		return listen.Cast{}, errors.New("listening isn't available")
	}
	return a.listen.GetCast(slug)
}

// SaveCast gives a character a voice ("" = automatic).
func (a *App) SaveCast(slug, key, voice string) (listen.Cast, error) {
	if a.listen == nil {
		return listen.Cast{}, errors.New("listening isn't available")
	}
	return a.listen.SaveCast(slug, key, voice)
}

// RemoveVoices deletes the downloaded voice and voice program.
func (a *App) RemoveVoices() (listen.PackStatus, error) {
	if a.listen == nil {
		return listen.PackStatus{}, errors.New("listening isn't available")
	}
	err := a.listen.RemoveVoices()
	return a.listen.PackStatus(), err
}

// GetListeningAudio reports how much rendered audio is kept.
func (a *App) GetListeningAudio() (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.Usage(), nil
}

// ClearListeningAudio deletes stored audio (it renders again when played).
func (a *App) ClearListeningAudio() (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.ClearAudio(), nil
}
func (a *App) UpdateNovel(slug string) (map[string]any, error)  { return a.svc.UpdateNovel(slug) }
func (a *App) RetryMissing(slug string) (map[string]any, error) { return a.svc.RetryMissing(slug) }

// TranslateNovel translates a foreign novel's saved chapters now.
func (a *App) TranslateNovel(slug string) (map[string]any, error) { return a.svc.TranslateNovel(slug) }
func (a *App) CatchUp() (map[string]any, error)                   { return a.svc.CatchUp() }
func (a *App) RedownloadNovel(slug string) (map[string]any, error) {
	return a.svc.RedownloadNovel(slug)
}
func (a *App) SetReading(slug string, chapter int) error { return a.svc.SetReading(slug, chapter) }

// NovelSites lists the supported novel sites for the Sites page.
func (a *App) NovelSites() []service.SiteInfo { return a.svc.Sites() }

// Platform tells the shared frontend which shell it runs in.
func (a *App) Platform() string { return "desktop" }

// Notify shows a system notification (the page only asks when it isn't in
// front).
func (a *App) Notify(title, body string) error {
	if a.ctx == nil || !a.svc.GetSettings().Notify {
		return nil
	}
	return runtime.SendNotification(a.ctx, runtime.NotificationOptions{
		ID: fmt.Sprint(time.Now().UnixNano()), Title: title, Body: body,
	})
}

// ShowNovelFolder opens a novel's folder in Explorer.
func (a *App) ShowNovelFolder(slug string) {
	if a.ctx == nil || a.svc.LibraryRoot() == "" || slug == "" || strings.ContainsAny(slug, `/\.`) {
		return
	}
	runtime.BrowserOpenURL(a.ctx, "file:///"+filepath.ToSlash(filepath.Join(a.svc.LibraryRoot(), slug)))
}

// ShowFileInFolder opens the folder that holds a saved file (EPUB, backup).
func (a *App) ShowFileInFolder(path string) {
	if a.ctx == nil || path == "" {
		return
	}
	runtime.BrowserOpenURL(a.ctx, "file:///"+filepath.ToSlash(filepath.Dir(path)))
}

// ---- Backup and restore ----

// GetBackupSizes says how big a backup would be.
func (a *App) GetBackupSizes() (service.BackupSizes, error) { return a.svc.GetBackupSizes() }

// StopBackup stops a backup or restore that's running.
func (a *App) StopBackup() { a.svc.StopBackup() }

// BackupLibrary asks where to save, then writes one zip with everything (or
// just the novels). Returns nil if the dialog is cancelled.
func (a *App) BackupLibrary(o service.BackupOptions) (*service.BackupInfo, error) {
	if a.ctx == nil {
		return nil, errors.New("app not ready")
	}
	home, _ := os.UserHomeDir()
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Back up library",
		DefaultDirectory: filepath.Join(home, "Documents"),
		DefaultFilename:  service.BackupFileName(),
		Filters:          []runtime.FileFilter{{DisplayName: "InkShelfs backup (*.zip)", Pattern: "*.zip"}},
	})
	if err != nil || dest == "" {
		return nil, err
	}
	if filepath.Ext(dest) == "" {
		dest += ".zip"
	}
	return a.svc.Backup(dest, o)
}

// ChooseBackup picks a backup file and describes what restoring would do.
// Returns nil if the dialog is cancelled.
func (a *App) ChooseBackup() (*service.BackupInfo, error) {
	if a.ctx == nil {
		return nil, errors.New("app not ready")
	}
	home, _ := os.UserHomeDir()
	src, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Restore from backup",
		DefaultDirectory: filepath.Join(home, "Documents"),
		Filters:          []runtime.FileFilter{{DisplayName: "InkShelfs backup (*.zip)", Pattern: "*.zip"}},
	})
	if err != nil || src == "" {
		return nil, err
	}
	return a.svc.InspectBackup(src)
}

// RestoreBackup merges a backup chosen with ChooseBackup.
func (a *App) RestoreBackup(path string, o service.RestoreOptions) (*service.RestoreResult, error) {
	return a.svc.Restore(path, o)
}
