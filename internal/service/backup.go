package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"novelarchiver/internal/archiver"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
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

// restorePlan is what's in a backup.
type restorePlan struct {
	info   *BackupInfo
	extra  map[string]*zip.File // settings.json and so on
	novels map[string]*library.Book
	series map[string]*manga.Book
	files  map[string][]*zip.File // by "library/<slug>" or "manga/<slug>"
}

// planRestore reads what's in a backup, and refuses one that isn't whole or
// isn't safe. It changes nothing.
func (a *Service) planRestore(zr *zip.Reader) (*restorePlan, error) {
	p := &restorePlan{extra: map[string]*zip.File{}, novels: map[string]*library.Book{}, series: map[string]*manga.Book{}, files: map[string][]*zip.File{}}
	seen := map[string]bool{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		low := strings.ToLower(f.Name) // Windows can't tell "A" from "a"
		if f.Name != path.Clean(f.Name) || !fs.ValidPath(f.Name) || strings.ContainsAny(f.Name, `\:`) || !f.Mode().IsRegular() || seen[low] {
			return nil, errors.New("this backup has unsafe file names, so nothing was changed")
		}
		seen[low] = true
		parts := strings.Split(f.Name, "/")
		if len(parts) == 1 {
			p.extra[f.Name] = f
			continue
		}
		if len(parts) < 3 || parts[0] != "library" && parts[0] != "manga" {
			continue // from a later version
		}
		key := parts[0] + "/" + parts[1]
		p.files[key] = append(p.files[key], f)
		switch {
		case len(parts) != 3:
		case parts[0] == "library" && parts[2] == "book.json":
			var b library.Book
			if err := readZipJSON(f, &b); err != nil || b.Slug != parts[1] || parts[1] != library.Slugify(parts[1]) {
				return nil, errDamaged
			}
			p.novels[parts[1]] = &b
		case parts[0] == "manga" && parts[2] == "series.json":
			var b manga.Book
			if err := readZipJSON(f, &b); err != nil || b.Slug != parts[1] {
				return nil, errDamaged
			}
			p.series[parts[1]] = &b
		}
	}
	mf := p.extra["manifest.json"]
	if mf == nil {
		return nil, errNotBackup
	}
	if err := readZipJSON(mf, &p.info); err != nil || p.info == nil || p.info.App != "NovelArchiver" {
		return nil, errNotBackup
	}
	if p.info.Version > backupVersion {
		return nil, errors.New("this backup was made by a newer version of InkShelfs. Update the app, then restore it")
	}
	if p.info.Version < 2 {
		p.info.NovelsOnly = true
	}
	for key := range p.files {
		slug := strings.TrimPrefix(strings.TrimPrefix(key, "library/"), "manga/")
		if strings.HasPrefix(key, "library/") && p.novels[slug] == nil || strings.HasPrefix(key, "manga/") && p.series[slug] == nil {
			return nil, errDamaged
		}
	}
	if len(p.novels) != p.info.Novels || len(p.series) != p.info.Manga {
		return nil, errDamaged
	}
	return p, nil
}

func (p *restorePlan) size() int64 {
	var n int64
	for _, list := range p.files {
		for _, f := range list {
			n += int64(f.UncompressedSize64)
		}
	}
	return n
}

// InspectBackup checks a backup and says what restoring it would do.
func (a *Service) InspectBackup(src string) (*BackupInfo, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, errors.New("couldn't open that file as a backup")
	}
	defer zr.Close()
	p, err := a.planRestore(&zr.Reader)
	if err != nil {
		return nil, err
	}
	info := p.info
	for _, b := range p.novels {
		if a.localNovel(b) != "" {
			info.Merged++
		} else {
			info.NewHere++
		}
	}
	info.NoManga = a.manga == nil && len(p.series) > 0
	if a.manga != nil {
		for _, b := range p.series {
			if b.URL != "" && a.manga.Store().FindByURL(b.URL) != "" {
				info.Merged++
			} else {
				info.NewHere++
			}
		}
	}
	info.Room = true
	if free, ok := freeSpace(a.store.Root); ok {
		info.Room = free > p.size()
	}
	info.Settings = a.isEmpty()
	info.Bytes = p.size()
	info.Path, info.FileName, info.SizeMb = src, filepath.Base(src), mb(info.Bytes)
	return info, nil
}

func (a *Service) isEmpty() bool {
	books, _ := a.store.List()
	if a.manga != nil {
		series, _ := a.manga.Store().List()
		return len(books)+len(series) == 0
	}
	return len(books) == 0
}

// localNovel finds this device's copy of a novel from the same site ("" if
// there's none). Another site's copy is another book.
func (a *Service) localNovel(b *library.Book) string {
	if b.URL != "" {
		return a.store.FindByURL(b.URL)
	}
	if mine, err := a.store.Load(b.Slug); err == nil && mine.URL == "" && mine.FirstChapterURL == b.FirstChapterURL {
		return b.Slug
	}
	return ""
}

// restore is one restore being prepared.
type restore struct {
	a        *Service
	ctx      context.Context
	plan     *restorePlan
	progress func(int64)
	changes  changeSet
	res      *RestoreResult
	// Where things are prepared and set aside, beside each library so
	// they're on the same disk.
	novels, manga string
	// slugs are the folder each restored book ended up in, and merged the
	// ones that were already here.
	slugs      map[string]string // by "library/<slug>" or "manga/<slug>"
	merged     map[string]bool
	renumbered []string
}

func (a *Service) restoreList() string { return a.besideLibrary("restore.json") }

func (a *Service) restoreDirs() []string {
	dirs := []string{a.besideLibrary("restore")}
	if a.manga != nil {
		dirs = append(dirs, filepath.Join(filepath.Dir(a.manga.Store().Root), "restore-manga"))
	}
	return dirs
}

// undoRestore puts everything back after a restore that was cut off. It
// runs before anything reads the library.
func (a *Service) undoRestore() error {
	if p := a.restoreList(); p != "" {
		return undoChanges(p)
	}
	return nil
}

// Restore merges a backup into what's here. Nothing here is deleted. It's
// all prepared and checked first, then put in place at once; if anything
// goes wrong, everything is put back as it was.
func (a *Service) Restore(src string, o RestoreOptions) (*RestoreResult, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, errors.New("couldn't open that file as a backup")
	}
	defer zr.Close()
	plan, err := a.planRestore(&zr.Reader)
	if err != nil {
		return nil, err
	}
	if free, ok := freeSpace(a.store.Root); ok && free <= plan.size() {
		return nil, fmt.Errorf("there isn't enough space: restoring needs up to %s, and %s is free", mb(plan.size()), mb(free))
	}
	ctx, end, err := a.startLong()
	if err != nil {
		return nil, err
	}
	defer end()
	// Something left half done has to be put back before anything else.
	if err := a.undoRestore(); err != nil {
		return nil, err
	}

	dirs := a.restoreDirs()
	clean := func() {
		if exists(a.restoreList()) {
			return // not put back yet: what was set aside is still needed
		}
		for _, d := range dirs {
			_ = os.RemoveAll(d)
		}
	}
	clean()
	defer clean()
	r := &restore{a: a, ctx: ctx, plan: plan, progress: a.progress(plan.size(), true), changes: changeSet{path: a.restoreList()},
		res: &RestoreResult{Skipped: []string{}}, novels: dirs[0], slugs: map[string]string{}, merged: map[string]bool{}}
	staged, err := library.Open(filepath.Join(r.novels, "new"))
	if err != nil {
		return nil, err
	}
	for slug, b := range plan.novels {
		if err := r.stageNovel(staged, slug, b); err != nil {
			return nil, restoreError(err)
		}
	}
	var stagedManga *manga.Store
	if a.manga != nil {
		r.manga = dirs[1]
		if stagedManga, err = manga.OpenStore(filepath.Join(r.manga, "new")); err != nil {
			return nil, err
		}
		for slug, b := range plan.series {
			if err := r.stageSeries(stagedManga, slug, b); err != nil {
				return nil, restoreError(err)
			}
		}
	} else if n := len(plan.series); n > 0 {
		r.res.Skipped = append(r.res.Skipped, fmt.Sprintf("%d manga series: this device can't show manga", n))
	}
	if ctx.Err() != nil {
		return nil, errStopped
	}

	// Now put it all in place, with nothing else changing a book.
	put := func() error {
		return a.store.Exclusive(func() error {
			if err := r.mergeNovels(staged); err != nil {
				return err
			}
			if stagedManga != nil {
				if err := r.mergeSeries(stagedManga); err != nil {
					return err
				}
			}
			return r.changes.apply()
		})
	}
	if a.manga != nil {
		err = a.manga.Exclusive(put)
	} else {
		err = put()
	}
	if err != nil {
		return nil, restoreError(err)
	}

	for _, slug := range r.renumbered {
		a.store.Renumbered(slug)
	}
	r.restoreJobs()
	if o.Settings {
		r.restoreSettings()
	}
	r.progress(0)
	a.emitRaw("library", map[string]any{})
	a.wakeTrickle()
	return r.res, nil
}

func restoreError(err error) error {
	if fetch.IsDiskFull(err) {
		return errors.New("there wasn't enough space, so nothing was changed")
	}
	return err
}

// extract writes one file of the backup, checking it as it's read.
func (r *restore) extract(f *zip.File, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	return errors.Join(readZip(r.ctx, f, out, r.progress), out.Sync(), out.Close())
}

// stageNovel unpacks one novel: all of it if it's new here, else whatever
// this device's copy might be missing.
func (r *restore) stageNovel(staged *library.Store, slug string, b *library.Book) error {
	key := "library/" + slug
	local := r.a.localNovel(b)
	r.merged[key] = local != ""
	dst := slug
	if local != "" {
		r.slugs[key] = local
	} else {
		if exists(filepath.Join(r.a.store.Root, slug)) || r.taken("library/", slug) {
			dst = r.freeSlug("library/", slug, func(s string) bool { return exists(filepath.Join(r.a.store.Root, s)) })
		}
		r.slugs[key] = dst
	}
	for _, f := range r.plan.files[key] {
		rel := strings.TrimPrefix(f.Name, key+"/")
		if local != "" && strings.HasPrefix(rel, "img/") && exists(filepath.Join(r.a.store.Root, local, filepath.FromSlash(rel))) {
			continue
		}
		if err := r.extract(f, filepath.Join(staged.Root, slug, filepath.FromSlash(rel))); err != nil {
			return err
		}
	}
	// A backup from an older version is brought up to date like a library.
	if err := staged.Migrate(slug); err != nil {
		return errDamaged
	}
	if local == "" {
		if dst != slug {
			nb, err := staged.Load(slug)
			if err != nil {
				return err
			}
			if err := os.Rename(filepath.Join(staged.Root, slug), filepath.Join(staged.Root, dst)); err != nil {
				return err
			}
			nb.Slug = dst
			if err := staged.Save(nb); err != nil {
				return err
			}
		}
		r.changes.add(filepath.Join(staged.Root, dst), filepath.Join(r.a.store.Root, dst), filepath.Join(r.novels, "old"))
		r.res.Added++
	}
	return nil
}

// taken reports whether a restored book is already going to that folder.
func (r *restore) taken(prefix, slug string) bool {
	for key, s := range r.slugs {
		if s == slug && strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func (r *restore) freeSlug(prefix, slug string, used func(string) bool) string {
	for i := 2; ; i++ {
		s := fmt.Sprintf("%s-%d", slug, i)
		_, inBackup := r.plan.files[prefix+s]
		if !used(s) && !inBackup && !r.taken(prefix, s) {
			return s
		}
	}
}

// mergeNovels works out the changes to novels that are already here. It
// runs while nothing else can change them.
func (r *restore) mergeNovels(staged *library.Store) error {
	st := r.a.store
	old := filepath.Join(r.novels, "old")
	for slug := range r.plan.novels {
		key := "library/" + slug
		if !r.merged[key] {
			continue
		}
		local := r.slugs[key]
		b, err := st.Load(local)
		if err != nil {
			return err
		}
		other, err := staged.Load(slug)
		if err != nil {
			return errDamaged
		}
		theirs, mine := staged.Reading(slug), st.Reading(local)
		c := archiver.MergeCopy(b, other, func(id int) bool { return exists(staged.ChapterFile(slug, id)) })
		if c.Renumbered {
			r.renumbered = append(r.renumbered, local)
		}
		for _, id := range c.Files {
			to := c.IDs[id]
			r.changes.add(staged.ChapterFile(slug, id), st.ChapterFile(local, to), old)
			if en := staged.TranslationFile(slug, id); exists(en) {
				r.changes.add(en, st.TranslationFile(local, to), old)
			}
		}
		r.res.Chapters += len(c.Files)
		// Anything else this copy doesn't have: images, the cover, and
		// what was set up for listening.
		dir := filepath.Join(staged.Root, slug)
		if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			top := strings.Split(filepath.ToSlash(rel), "/")[0]
			to := filepath.Join(st.Root, local, rel)
			switch {
			case top == "chapters", top == "book.json", top == "reading.json", exists(to):
			case strings.HasPrefix(top, "cover") && b.CoverFile != "":
			default:
				r.changes.add(p, to, old)
			}
			return nil
		}); err != nil {
			return err
		}
		if b.CoverFile == "" {
			b.CoverFile = other.CoverFile
		}
		prepared := filepath.Join(r.novels, "merged", local)
		if err := writeJSONFile(filepath.Join(prepared, "book.json"), b); err != nil {
			return err
		}
		merged := mergeReading(mine, theirs, c.IDs)
		if err := writeJSONFile(filepath.Join(prepared, "reading.json"), merged); err != nil {
			return err
		}
		r.changes.add(filepath.Join(prepared, "book.json"), filepath.Join(st.Root, local, "book.json"), old)
		r.changes.add(filepath.Join(prepared, "reading.json"), filepath.Join(st.Root, local, "reading.json"), old)
		r.res.Merged++
	}
	return nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return library.ReplaceFile(path, data)
}

// mergeReading joins two readers' marks and places. A chapter read in
// either copy stays read, and the most recent place is used. When it can't
// be told which that is, this device's place is kept, and the other one can
// be gone back to.
func mergeReading(mine, theirs library.Reading, ids map[int]int) library.Reading {
	out := mine
	out.Marked = true
	read := map[int]bool{}
	for _, id := range mine.Read {
		read[id] = true
	}
	for _, id := range theirs.Read {
		if to, ok := ids[id]; ok {
			read[to] = true
		}
	}
	out.Read = slices.Sorted(maps.Keys(read))
	// Places are saved by chapter ID; their numbers follow from it.
	there, ok := ids[theirs.File]
	if !ok || theirs.Chapter == 0 {
		return out
	}
	place := theirs.Place
	place.File = there
	switch {
	case mine.Chapter == 0, theirs.At.After(mine.At) && !mine.At.IsZero():
		out.Place, out.At = place, theirs.At
		if theirs.ListenedAt.After(mine.ListenedAt) {
			out.ListenedAt = theirs.ListenedAt
		}
	case (theirs.At.IsZero() || mine.At.IsZero() || theirs.At.Equal(mine.At)) && mine.Back == nil && mine.File != there:
		out.Back = &place
	}
	return out
}

func (r *restore) stageSeries(staged *manga.Store, slug string, b *manga.Book) error {
	key := "manga/" + slug
	st := r.a.manga.Store()
	local := ""
	if b.URL != "" {
		local = st.FindByURL(b.URL)
	}
	r.merged[key] = local != ""
	dst := slug
	switch {
	case local != "":
		dst = local
	case exists(st.Dir(slug)) || r.taken("manga/", slug):
		dst = r.freeSlug("manga/", slug, func(s string) bool { return exists(st.Dir(s)) })
	}
	r.slugs[key] = dst
	for _, f := range r.plan.files[key] {
		if err := r.extract(f, filepath.Join(staged.Dir(slug), filepath.FromSlash(strings.TrimPrefix(f.Name, key+"/")))); err != nil {
			return err
		}
	}
	if err := manga.Migrate(staged, slug, r.a.manga.GetSettings().AutoDownloadNew); err != nil {
		return errDamaged
	}
	if local == "" {
		if dst != slug {
			if err := os.Rename(staged.Dir(slug), staged.Dir(dst)); err != nil {
				return err
			}
			nb, err := staged.Load(dst)
			if err != nil {
				return err
			}
			if err := staged.Save(nb); err != nil {
				return err
			}
		}
		r.changes.add(staged.Dir(dst), st.Dir(dst), filepath.Join(r.manga, "old"))
		r.res.Added++
	}
	return nil
}

func (r *restore) mergeSeries(staged *manga.Store) error {
	st := r.a.manga.Store()
	old := filepath.Join(r.manga, "old")
	for slug := range r.plan.series {
		key := "manga/" + slug
		if !r.merged[key] {
			continue
		}
		local := r.slugs[key]
		b, err := st.Load(local)
		if err != nil {
			return err
		}
		other, err := staged.Load(slug)
		if err != nil {
			return errDamaged
		}
		c := manga.MergeCopy(b, other, func(k int) bool {
			files, _ := staged.PageFiles(slug, k)
			return len(files) > 0
		})
		for _, k := range c.Pages {
			r.changes.add(staged.ChapterDir(slug, k), st.ChapterDir(local, c.Keys[k]), old)
		}
		r.res.Chapters += len(c.Pages)
		if b.CoverFile == "" && other.CoverFile != "" && !exists(filepath.Join(st.Dir(local), other.CoverFile)) {
			if from := filepath.Join(staged.Dir(slug), other.CoverFile); exists(from) {
				b.CoverFile = other.CoverFile
				r.changes.add(from, filepath.Join(st.Dir(local), other.CoverFile), old)
			}
		}
		prepared := filepath.Join(r.manga, "merged", local, "series.json")
		if err := writeJSONFile(prepared, b); err != nil {
			return err
		}
		r.changes.add(prepared, filepath.Join(st.Dir(local), "series.json"), old)
		r.res.Merged++
	}
	return nil
}

// restoreJobs puts the backup's unfinished jobs in the list, paused, and
// makes one for any restored book with chapters still waiting.
func (r *restore) restoreJobs() {
	a := r.a
	var list, add []jobs.Job
	if f := r.plan.extra["jobs.json"]; f != nil {
		_ = readZipJSON(f, &list)
	}
	for _, j := range list {
		key := "library/" + j.Slug
		if j.Media == manga.Media {
			key = "manga/" + j.Slug
		}
		slug, ok := r.slugs[key]
		if !ok || r.merged[key] {
			continue // what's here already has its own, for its own chapters
		}
		j.Slug = slug
		add = append(add, j)
	}
	for key, slug := range r.slugs {
		if r.merged[key] {
			continue
		}
		if strings.HasPrefix(key, "library/") {
			if b, err := a.store.Load(slug); err == nil && archiver.HasWork(b) {
				add = append(add, withArgs(a.bookJob(b, jobs.Download), downloadArgs{SkipImages: !a.GetSettings().KeepImages}))
			}
		} else if j, ok := a.manga.DownloadJob(slug); ok {
			add = append(add, j)
		}
	}
	a.jobs.Restore(add)
}

func (r *restore) restoreSettings() {
	if f := r.plan.extra["settings.json"]; f != nil {
		s := r.a.GetSettings()
		if readZipJSON(f, &s) == nil {
			_, _ = r.a.SaveSettings(s)
		}
	}
	if f := r.plan.extra["manga-settings.json"]; f != nil && r.a.manga != nil {
		s := r.a.manga.GetSettings()
		if readZipJSON(f, &s) == nil {
			_, _ = r.a.manga.SaveSettings(s)
		}
	}
	if f := r.plan.extra["client.json"]; f != nil {
		_ = readZipJSON(f, &r.res.Client)
	}
}
