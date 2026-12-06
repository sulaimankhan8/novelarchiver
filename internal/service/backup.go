package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/manga"
)

// A backup is a zip:
//
//	manifest.json        BackupInfo
//	settings.json        Settings
//	client.json          settings the page keeps (reading, listening…)
//	jobs.json            jobs that weren't finished
//	manga-settings.json  manga.Settings
//	library/<slug>/...   every file of every novel (book.json, chapters,
//	                     images, cover, reading.json, cast, pronunciation)
//	manga/<slug>/...     every file of every manga series
//
// Version 1 had no manga, jobs or client.json. Made audio, voices and the
// site window's sign-ins are never included.
const backupVersion = 2

// BackupInfo describes a backup file.
type BackupInfo struct {
	App       string    `json:"app"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	Novels    int       `json:"novels"`
	Chapters  int       `json:"chapters"`
	// Manga is how many manga series it has. NovelsOnly: manga was left
	// out (or it's from before backups had any).
	Manga         int   `json:"manga"`
	MangaChapters int   `json:"mangaChapters"`
	NovelsOnly    bool  `json:"novelsOnly"`
	Bytes         int64 `json:"bytes"` // of what's inside
	// Filled in by InspectBackup for this device:
	Path     string `json:"path,omitempty"`
	FileName string `json:"fileName,omitempty"`
	NewHere  int    `json:"newHere"` // novels and series
	Merged   int    `json:"merged"`
	SizeMb   string `json:"sizeMb,omitempty"`
	// NoManga: it has manga, but this device can't show any.
	NoManga bool `json:"noManga"`
	// Room is false when there isn't enough space to restore it.
	Room bool `json:"room"`
	// Settings suggests using the backup's settings: nothing is here yet.
	Settings bool `json:"settings"`
}

// BackupSizes is how big each kind of backup would be.
type BackupSizes struct {
	Everything int64 `json:"everything"`
	Novels     int64 `json:"novels"`
	Manga      int   `json:"manga"` // series
}

// BackupOptions say what goes in a backup.
type BackupOptions struct {
	NovelsOnly bool `json:"novelsOnly"`
	// Client are the page's own settings, kept as they are.
	Client map[string]string `json:"client,omitempty"`
}

// RestoreOptions say how to restore one.
type RestoreOptions struct {
	// Settings replaces this device's settings with the backup's.
	Settings bool `json:"settings"`
}

// RestoreResult reports a restore.
type RestoreResult struct {
	Added    int `json:"added"`    // novels and series
	Merged   int `json:"merged"`   // ones that were already here
	Chapters int `json:"chapters"` // chapters added to those
	// Skipped says what wasn't restored, and why.
	Skipped []string `json:"skipped"`
	// Client are the page's settings, to use when the settings were
	// replaced.
	Client map[string]string `json:"client,omitempty"`
}

var (
	errNotBackup = errors.New("this file isn't an InkShelfs (or NovelArchiver) backup")
	errDamaged   = errors.New("this backup is damaged or incomplete, so nothing was changed")
	errStopped   = errors.New("stopped")
)

// SetManga lets backups include manga.
func (a *Service) SetManga(m *manga.Service) {
	a.manga = m
	if a.ready() == nil && m != nil && !exists(a.restoreList()) {
		_ = os.RemoveAll(a.restoreDirs()[1]) // left by a restore that was cut off
	}
}

// BackupFileName suggests a name for today's backup.
func BackupFileName() string {
	return "InkShelfs backup " + time.Now().Format("2006-01-02") + ".zip"
}

// GetBackupSizes says how big a backup would be.
func (a *Service) GetBackupSizes() (BackupSizes, error) {
	if err := a.ready(); err != nil {
		return BackupSizes{}, err
	}
	var s BackupSizes
	for _, f := range a.backupFiles(true) {
		s.Novels += f.size
	}
	s.Everything = s.Novels
	if a.manga != nil {
		books, err := a.manga.Store().List()
		if err != nil {
			return s, err
		}
		s.Manga = len(books)
		for _, f := range a.backupFiles(false) {
			if strings.HasPrefix(f.name, "manga/") {
				s.Everything += f.size
			}
		}
	}
	return s, nil
}

type backupFile struct {
	name, path string
	size       int64
}

// backupFiles lists every file of every book for a backup.
func (a *Service) backupFiles(novelsOnly bool) []backupFile {
	var out []backupFile
	walk := func(prefix, root, dir string) {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // deleted meanwhile
			}
			name := d.Name()
			if d.IsDir() {
				// Made audio can be made again (and can be gigabytes), and
				// pages still downloading aren't a chapter yet.
				if p == filepath.Join(dir, "audio") || strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".old") {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			rel, rerr := filepath.Rel(root, p)
			if err == nil && rerr == nil && info.Mode().IsRegular() && !strings.HasSuffix(name, ".tmp") {
				out = append(out, backupFile{prefix + filepath.ToSlash(rel), p, info.Size()})
			}
			return nil
		})
	}
	books, _ := a.store.List()
	for _, b := range books {
		walk("library/", a.store.Root, filepath.Join(a.store.Root, b.Slug))
	}
	if !novelsOnly && a.manga != nil {
		st := a.manga.Store()
		series, _ := st.List()
		for _, b := range series {
			walk("manga/", st.Root, st.Dir(b.Slug))
		}
	}
	return out
}

// startLong begins a backup or restore: one at a time, with every job
// stopped until the function it returns is called.
func (a *Service) startLong() (context.Context, func(), error) {
	a.mu.Lock()
	if a.stopLong != nil {
		a.mu.Unlock()
		return nil, nil, errors.New("a backup or restore is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopLong = cancel
	a.mu.Unlock()
	release := a.jobs.Hold()
	return ctx, func() {
		release()
		cancel()
		a.mu.Lock()
		a.stopLong = nil
		a.mu.Unlock()
	}, nil
}

// StopBackup stops a backup or restore that's running. A restore puts
// everything back as it was.
func (a *Service) StopBackup() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopLong != nil {
		a.stopLong()
	}
}

// progress reports how far a backup or restore is, a few times a second.
func (a *Service) progress(total int64, restore bool) func(n int64) {
	var done int64
	var last time.Time
	return func(n int64) {
		done += n
		if n == 0 || time.Since(last) > 250*time.Millisecond {
			last = time.Now()
			a.emitRaw("backup", map[string]any{"done": min(done, total), "total": total, "restore": restore})
		}
	}
}

// copyTo copies until ctx ends.
func copyTo(ctx context.Context, w io.Writer, r io.Reader, progress func(int64)) error {
	buf := make([]byte, 256<<10)
	for {
		if ctx.Err() != nil {
			return errStopped
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			progress(int64(n))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Backup writes everything (or just the novels) to dest. A file already
// there stays until the new one is complete and has been checked. Progress
// arrives as "backup" events.
func (a *Service) Backup(dest string, o BackupOptions) (*BackupInfo, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	ctx, end, err := a.startLong()
	if err != nil {
		return nil, err
	}
	defer end()

	info := &BackupInfo{App: "NovelArchiver", Version: backupVersion, CreatedAt: time.Now(), NovelsOnly: o.NovelsOnly || a.manga == nil}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	info.Novels = len(books)
	for _, b := range books {
		ok, _, _, _ := b.Counts()
		info.Chapters += ok
	}
	if !info.NovelsOnly {
		series, err := a.manga.Store().List()
		if err != nil {
			return nil, err
		}
		info.Manga = len(series)
		for _, b := range series {
			ok, _, _, _ := b.Counts()
			info.MangaChapters += ok
		}
	}
	files := a.backupFiles(info.NovelsOnly)
	for _, f := range files {
		info.Bytes += f.size
	}
	if free, ok := freeSpace(filepath.Dir(dest)); ok && free < info.Bytes {
		return nil, fmt.Errorf("there isn't enough space there: the backup needs up to %s, and %s is free", mb(info.Bytes), mb(free))
	}

	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(tmp)
		}
	}()
	zw := zip.NewWriter(f)
	writeJSON := func(name string, v any) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(v)
	}
	var left []jobs.Job
	for _, j := range a.jobs.Snapshot().Jobs {
		if j.Kind == jobs.Download || j.Kind == jobs.Edits {
			if j.Media == Novel || !info.NovelsOnly {
				j.Progress = nil
				left = append(left, j)
			}
		}
	}
	err = errors.Join(
		writeJSON("manifest.json", info), writeJSON("settings.json", a.GetSettings()),
		writeJSON("client.json", o.Client), writeJSON("jobs.json", left))
	if err == nil && !info.NovelsOnly {
		err = writeJSON("manga-settings.json", a.manga.GetSettings())
	}
	if err != nil {
		return nil, backupError(err)
	}
	progress := a.progress(info.Bytes*2, false) // written, then read back
	for _, bf := range files {
		if err := addToZip(ctx, zw, bf, progress); err != nil {
			return nil, backupError(err)
		}
	}
	if err := errors.Join(zw.Close(), f.Sync(), f.Close()); err != nil {
		return nil, backupError(err)
	}

	// Read it all back before calling it saved.
	zr, err := zip.OpenReader(tmp)
	if err != nil {
		return nil, fmt.Errorf("the backup couldn't be read back, so it wasn't kept: %w", err)
	}
	plan, err := a.planRestore(&zr.Reader)
	if err == nil && (len(plan.novels) != info.Novels || len(plan.series) != info.Manga) {
		err = errDamaged
	}
	for _, zf := range zr.File {
		if err != nil {
			break
		}
		err = readZip(ctx, zf, io.Discard, progress)
	}
	zr.Close()
	if errors.Is(err, errStopped) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("the backup couldn't be read back, so it wasn't kept: %w", err)
	}
	if err := move(tmp, dest); err != nil {
		return nil, err
	}
	done = true
	progress(0)
	info.Path, info.FileName = dest, filepath.Base(dest)
	if st, err := os.Stat(dest); err == nil {
		info.SizeMb = mb(st.Size())
	}
	return info, nil
}

func backupError(err error) error {
	if fetch.IsDiskFull(err) {
		return errors.New("there wasn't enough space for the backup, so it wasn't kept")
	}
	return err
}

func addToZip(ctx context.Context, zw *zip.Writer, bf backupFile, progress func(int64)) error {
	src, err := os.Open(bf.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // a cover or image replaced just now
	}
	if err != nil {
		return err
	}
	defer src.Close()
	// Images are already compressed; Store keeps the backup fast.
	method := zip.Deflate
	switch strings.ToLower(path.Ext(bf.name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif":
		method = zip.Store
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: bf.name, Method: method, Modified: time.Now()})
	if err != nil {
		return err
	}
	return copyTo(ctx, w, src, progress)
}

func readZip(ctx context.Context, f *zip.File, w io.Writer, progress func(int64)) error {
	rc, err := f.Open()
	if err != nil {
		return errDamaged
	}
	defer rc.Close()
	err = copyTo(ctx, w, rc, progress)
	if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errDamaged
	}
	return err
}

func readZipJSON(f *zip.File, v any) error {
	rc, err := f.Open()
	if err != nil {
		return errDamaged
	}
	defer rc.Close()
	if err := json.NewDecoder(io.LimitReader(rc, 256<<20)).Decode(v); err != nil {
		return errDamaged
	}
	return nil
}

func mb(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
