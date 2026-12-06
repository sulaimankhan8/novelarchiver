package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"novelarchiver/internal/jobs"
	"novelarchiver/internal/service"
)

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
