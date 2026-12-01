package service

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
	"novelarchiver/internal/manga"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	return openTest(t, t.TempDir(), false)
}

// openTest opens the app in dir, with manga or without, with no job
// running.
func openTest(t *testing.T, dir string, withManga bool) *Service {
	t.Helper()
	svc := New(filepath.Join(dir, "library"))
	if err := svc.ready(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Shutdown)
	if withManga {
		m, err := manga.NewService(filepath.Join(dir, "manga", "library"), manga.ServiceOptions{NoBrowser: true, Jobs: svc.Jobs()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Shutdown)
		svc.SetManga(m)
	}
	return svc
}

func check(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func textOf(slug string, i int) string { return fmt.Sprintf("<p>the text of %s %d</p>", slug, i) }

func addBook(t *testing.T, s *library.Store, slug, url string, n int, okUpTo int) {
	t.Helper()
	b := &library.Book{Slug: slug, Title: slug, URL: url, SiteName: "Test", TOCMode: "list", Schema: library.Schema}
	for i := 1; i <= n; i++ {
		c := library.Chapter{Number: i, Title: fmt.Sprintf("Chapter %d", i), URL: fmt.Sprintf("%s/%d", url, i), Index: i}
		if i <= okUpTo {
			c.State = library.StateOK
			check(t, s.WriteChapter(slug, i, textOf(slug, i)))
		}
		b.Chapters = append(b.Chapters, c)
	}
	check(t, s.Save(b))
}

func addSeries(t *testing.T, s *manga.Store, slug string, n, okUpTo int) {
	t.Helper()
	b := &manga.Book{Slug: slug, Title: slug, URL: "https://comics.test/" + slug, SiteName: "Comics", Schema: manga.Schema}
	for i := 1; i <= n; i++ {
		c := manga.Chapter{Key: 10 + i, Number: i, Title: fmt.Sprint(i), URL: fmt.Sprintf("https://comics.test/%s/%d", slug, i)}
		if i <= okUpTo {
			c.State, c.Pages, c.Bytes = manga.StateOK, 2, 20
			check(t, os.MkdirAll(s.ChapterDir(slug, c.Key), 0o755))
			for p := 1; p <= 2; p++ {
				check(t, os.WriteFile(filepath.Join(s.ChapterDir(slug, c.Key), fmt.Sprintf("%03d.png", p)), []byte(fmt.Sprintf("%s %d page %d", slug, i, p)), 0o644))
			}
		}
		b.Chapters = append(b.Chapters, c)
	}
	check(t, s.Save(b))
}

// files lists everything under dir with a hash of its contents. UpdatedAt
// and file times don't count.
func files(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range dirs {
		check(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			rel, _ := filepath.Rel(filepath.Dir(dir), p)
			out[filepath.ToSlash(rel)] = fmt.Sprintf("%x", sha1.Sum(data))
			return err
		}))
	}
	return out
}

func roots(a *Service) []string {
	out := []string{a.store.Root}
	if a.manga != nil {
		out = append(out, a.manga.Store().Root)
	}
	return out
}

// T14: everything comes back exactly as it was, jobs included (paused).
func TestBackupEverythingAndRestore(t *testing.T) {
	src := openTest(t, t.TempDir(), true)
	addBook(t, src.store, "alpha", "https://example.com/alpha", 5, 5)
	addBook(t, src.store, "beta", "https://example.com/beta", 3, 1)
	addSeries(t, src.manga.Store(), "comic", 4, 3)
	st := src.store
	check(t, st.SetReading("alpha", 2), st.SetLine("alpha", 2, 9, 0.5), st.SetReading("alpha", 5), st.MarkRead("alpha", 1, 1, true),
		st.WriteFile("alpha", "img/a.png", []byte("picture")), st.WriteFile("alpha", "cast.json", []byte(`{"x":1}`)),
		src.manga.SetReading("comic", 12, 1), src.manga.MarkRead("comic", []int{11}, true), src.manga.SetReadMode("comic", "spread"))
	_, err := st.Update("beta", func(b *library.Book) error {
		b.ByNumber(2).Wanted, b.KeepUp = true, true
		b.ByNumber(3).New = true
		// As after a site added a chapter in front.
		for i := range b.Chapters {
			c := &b.Chapters[i]
			id := c.ID()
			c.Number++
			c.SetID(id)
		}
		return nil
	})
	check(t, err)
	src.jobs.Add(jobs.Job{Media: Novel, Kind: jobs.Download, Slug: "beta", Title: "beta"}, true)
	set := src.GetSettings()
	set.Theme, set.Speed = "sepia", "fast"
	_, err = src.SaveSettings(set)
	check(t, err)
	// Things that are never included.
	check(t, os.MkdirAll(filepath.Join(st.AudioDir("alpha"), "0001"), 0o755), os.MkdirAll(src.manga.Store().ChapterDir("comic", 14)+".part", 0o755))
	noise := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(noise)
	check(t, os.WriteFile(filepath.Join(st.AudioDir("alpha"), "0001", "block.wav"), noise, 0o644),
		os.WriteFile(filepath.Join(src.manga.Store().ChapterDir("comic", 14)+".part", "001.png"), noise, 0o644))

	sizes, err := src.GetBackupSizes()
	check(t, err)
	if sizes.Manga != 1 || sizes.Novels == 0 || sizes.Everything <= sizes.Novels || sizes.Everything > 1<<19 {
		t.Errorf("sizes = %+v", sizes)
	}
	file := filepath.Join(t.TempDir(), "backup.zip")
	info, err := src.Backup(file, BackupOptions{Client: map[string]string{"na-reader": `{"size":21}`}})
	check(t, err)
	if info.Novels != 2 || info.Chapters != 6 || info.Manga != 1 || info.MangaChapters != 3 || info.NovelsOnly {
		t.Errorf("info = %+v", info)
	}
	if _, err := os.Stat(file + ".part"); err == nil {
		t.Error("the unfinished file is still there")
	}

	dst := openTest(t, t.TempDir(), true)
	insp, err := dst.InspectBackup(file)
	check(t, err)
	if insp.NewHere != 3 || insp.Merged != 0 || !insp.Settings || !insp.Room || insp.NoManga {
		t.Errorf("inspect = %+v", insp)
	}
	res, err := dst.Restore(file, RestoreOptions{Settings: true})
	check(t, err)
	if res.Added != 3 || res.Merged != 0 || len(res.Skipped) != 0 || res.Client["na-reader"] != `{"size":21}` {
		t.Errorf("restore = %+v", res)
	}
	check(t, os.RemoveAll(st.AudioDir("alpha")), os.RemoveAll(src.manga.Store().ChapterDir("comic", 14)+".part"))
	want, got := files(t, roots(src)...), files(t, roots(dst)...)
	for f, h := range want {
		if got[f] != h {
			t.Errorf("%s isn't the same", f)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d files, want %d", len(got), len(want))
	}
	r := dst.store.Reading("alpha")
	if r.Chapter != 5 || r.Back == nil || r.Back.Chapter != 2 || r.Back.Para != 9 || !r.HasRead(1) {
		t.Errorf("place = %+v, back %+v", r, r.Back)
	}
	if text, _ := dst.store.ReadChapter("beta", 2); text != textOf("beta", 1) {
		t.Errorf("beta's chapter 2 (renumbered) holds %q", text)
	}
	if s := dst.GetSettings(); s.Theme != "sepia" || s.Speed != "fast" {
		t.Errorf("settings = %+v", s)
	}
	list := dst.GetJobs().Jobs
	if len(list) != 1 || list[0].State != jobs.Paused || list[0].Why != jobs.Copied || list[0].Slug != "beta" {
		t.Errorf("jobs = %+v", list)
	}
	dst.StartJobs()
	time.Sleep(50 * time.Millisecond)
	if list = dst.GetJobs().Jobs; len(list) != 1 || list[0].State != jobs.Paused {
		t.Errorf("a restored job started by itself: %+v", list)
	}

	// Novels only, and a device that can't show manga.
	only := filepath.Join(t.TempDir(), "novels.zip")
	info, err = src.Backup(only, BackupOptions{NovelsOnly: true})
	check(t, err)
	if !info.NovelsOnly || info.Manga != 0 || info.Novels != 2 {
		t.Errorf("novels only = %+v", info)
	}
	plain := openTest(t, t.TempDir(), false)
	insp, err = plain.InspectBackup(file)
	check(t, err)
	if !insp.NoManga {
		t.Error("it should say manga can't be shown here")
	}
	res, err = plain.Restore(file, RestoreOptions{})
	check(t, err)
	if res.Added != 2 || len(res.Skipped) != 1 || plain.GetSettings().Theme == "sepia" {
		t.Errorf("without manga: %+v, theme %s", res, plain.GetSettings().Theme)
	}
}

// What's already here is never replaced: the two copies are joined.
func TestRestoreJoinsWhatIsHere(t *testing.T) {
	src := openTest(t, t.TempDir(), true)
	addBook(t, src.store, "alpha", "https://example.com/alpha", 6, 5)
	addBook(t, src.store, "same-name", "https://one.example/x", 2, 2)
	addSeries(t, src.manga.Store(), "comic", 5, 4)
	check(t, src.store.MarkRead("alpha", 1, 2, true), src.store.SetReading("alpha", 4), src.store.WriteFile("alpha", "img/a.png", []byte("theirs")),
		src.manga.SetReading("comic", 13, 1), src.manga.MarkRead("comic", []int{11}, true))
	file := filepath.Join(t.TempDir(), "backup.zip")
	_, err := src.Backup(file, BackupOptions{})
	check(t, err)

	// Here, the site has since added a prologue and a chapter 7, so every
	// number and some IDs differ. Chapters 1 and 2 are saved, with this
	// device's own text.
	dst := openTest(t, t.TempDir(), true)
	b := &library.Book{Slug: "mine", Title: "alpha", URL: "http://www.example.com/alpha/", TOCMode: "list", Schema: library.Schema, KeepUp: true, NextID: 9}
	for i, n := range []int{0, 1, 2, 3, 4, 5, 7} { // it took chapter 6 down
		c := library.Chapter{Number: i + 1, Title: fmt.Sprintf("Chapter %d", n), URL: fmt.Sprintf("https://example.com/alpha/%d", n), Index: i, New: n == 7}
		c.SetID(n + 1)
		if n == 1 || n == 2 {
			c.State = library.StateOK
			check(t, os.MkdirAll(filepath.Dir(dst.store.ChapterFile("mine", 1)), 0o755),
				os.WriteFile(dst.store.ChapterFile("mine", n+1), []byte("my own copy"), 0o644))
		}
		b.Chapters = append(b.Chapters, c)
	}
	check(t, dst.store.Save(b), dst.store.SetReading("mine", 2), dst.store.SetLine("mine", 2, 4, 0), dst.store.MarkRead("mine", 3, 3, true),
		dst.store.WriteFile("mine", "img/a.png", []byte("mine")))
	addBook(t, dst.store, "same-name", "https://two.example/y", 1, 1) // another book
	addSeries(t, dst.manga.Store(), "comic", 2, 1)
	check(t, dst.manga.SetReading("comic", 11, 0))

	insp, err := dst.InspectBackup(file)
	check(t, err)
	if insp.NewHere != 1 || insp.Merged != 2 || insp.Settings {
		t.Errorf("inspect = %+v", insp)
	}
	before := dst.GetSettings()
	res, err := dst.Restore(file, RestoreOptions{})
	check(t, err)
	if res.Added != 1 || res.Merged != 2 || res.Chapters != 3+3 {
		t.Errorf("restore = %+v", res)
	}
	if dst.GetSettings() != before {
		t.Error("the settings changed")
	}
	b, err = dst.store.Load("mine")
	check(t, err)
	want := []string{"", "my own copy", "my own copy", textOf("alpha", 3), textOf("alpha", 4), textOf("alpha", 5), "", ""}
	if len(b.Chapters) != len(want) || !b.KeepUp || b.WantedCount() != 0 || b.NewCount() != 1 {
		t.Fatalf("%d chapters, waiting %d, new %d: %+v", len(b.Chapters), b.WantedCount(), b.NewCount(), b.Chapters)
	}
	for i, text := range want {
		got, _ := dst.store.ReadChapter("mine", i+1)
		if got != text || (b.Chapters[i].State == library.StateOK) != (text != "") || b.Chapters[i].Number != i+1 {
			t.Errorf("chapter %d (%s, %q) holds %q, want %q", i+1, b.Chapters[i].URL, b.Chapters[i].State, got, text)
		}
	}
	if b.Chapters[6].URL != "https://example.com/alpha/6" {
		t.Errorf("chapter 6, which only the backup knows, should go before 7: %+v", b.Chapters[6:])
	}
	// Read marks are joined; this device's place is the more recent one.
	r := dst.store.Reading("mine")
	if r.Chapter != 2 || r.Para != 4 || !r.HasRead(b.Chapters[1].ID()) || !r.HasRead(b.Chapters[2].ID()) || len(r.Read) != 2 {
		t.Errorf("reading = %+v", r)
	}
	if data, _ := os.ReadFile(filepath.Join(dst.store.Root, "mine", "img", "a.png")); string(data) != "mine" {
		t.Errorf("an image here was replaced: %q", data)
	}
	x, err := dst.store.Load("same-name")
	check(t, err)
	y, err := dst.store.Load("same-name-2")
	check(t, err)
	if x.URL != "https://two.example/y" || y.URL != "https://one.example/x" {
		t.Errorf("books with the same name: %s and %s", x.URL, y.URL)
	}
	if text, _ := dst.store.ReadChapter("same-name-2", 2); text != textOf("same-name", 2) {
		t.Errorf("same-name-2 holds %q", text)
	}
	c, err := dst.manga.Store().Load("comic")
	check(t, err)
	if ok, _, _, _ := c.Counts(); ok != 4 || len(c.Chapters) != 5 || c.ReadKey != 11 || !c.Chapters[0].Read || c.WantedCount() != 0 {
		t.Errorf("comic: %d saved of %d, at %d", ok, len(c.Chapters), c.ReadKey)
	}
	for _, ch := range c.Chapters[:4] {
		files, _ := dst.manga.Store().PageFiles("comic", ch.Key)
		data, _ := os.ReadFile(filepath.Join(dst.manga.Store().ChapterDir("comic", ch.Key), "002.png"))
		if len(files) != 2 || string(data) != fmt.Sprintf("comic %d page 2", ch.Number) {
			t.Errorf("comic %d: %d pages, page 2 is %q", ch.Number, len(files), data)
		}
	}

	// Doing it again changes nothing.
	res, err = dst.Restore(file, RestoreOptions{})
	check(t, err)
	if res.Added != 0 || res.Merged != 3 || res.Chapters != 0 {
		t.Errorf("restoring again = %+v", res)
	}
}

// Places: the most recent one is used; when it can't be told, this device's
// is kept, and the other one can be gone back to.
func TestMergeReading(t *testing.T) {
	now := time.Now()
	at := func(file int, when time.Time) library.Reading {
		return library.Reading{Place: library.Place{Chapter: file, File: file, Para: file}, At: when}
	}
	ids := map[int]int{3: 30, 5: 50}
	for what, tc := range map[string]struct {
		mine, theirs library.Reading
		file, back   int
	}{
		"theirs is newer":   {at(1, now), at(3, now.Add(time.Hour)), 30, 0},
		"mine is newer":     {at(1, now), at(3, now.Add(-time.Hour)), 1, 0},
		"same time":         {at(1, now), at(3, now), 1, 30},
		"no time":           {at(1, time.Time{}), at(3, now), 1, 30},
		"none here":         {library.Reading{}, at(5, time.Time{}), 50, 0},
		"none there":        {at(1, now), library.Reading{}, 1, 0},
		"theirs isn't here": {at(1, now), at(9, now.Add(time.Hour)), 1, 0},
	} {
		got := mergeReading(tc.mine, tc.theirs, ids)
		back := 0
		if got.Back != nil {
			back = got.Back.File
		}
		if got.File != tc.file || back != tc.back {
			t.Errorf("%s: at %d, back %d; want %d, %d", what, got.File, back, tc.file, tc.back)
		}
	}
}

// A backup made by the version before this one still restores, and is
// brought up to date. (Its books have no read marks or Keep up to date.)
func TestRestoreOldBackup(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name, text string) {
		w, err := zw.Create(name)
		check(t, err)
		_, err = io.WriteString(w, text)
		check(t, err)
	}
	put("manifest.json", `{"app":"NovelArchiver","version":1,"createdAt":"2026-11-20T10:00:00Z","novels":1,"chapters":3,"bytes":100}`)
	put("settings.json", `{"theme":"dark","speed":"fast","revise":"all","updateOnOpen":true}`)
	put("library/old/book.json", `{"slug":"old","title":"Old","url":"https://example.com/old","tocMode":"list","vars":{"id":"5","lastNew":"1","lastNewAt":"2026-11-19T10:00:00Z"},
		"chapters":[{"number":1,"title":"One","url":"https://example.com/old/1","index":0,"state":"ok"},{"number":2,"title":"Two","url":"https://example.com/old/2","index":1,"state":"ok"},
		{"number":3,"title":"Three","url":"https://example.com/old/3","index":2,"state":"ok"}],"addedAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-19T10:00:00Z"}`)
	put("library/old/reading.json", `{"chapter":2,"at":"2026-11-19T20:00:00Z"}`)
	for i := 1; i <= 3; i++ {
		put(fmt.Sprintf("library/old/chapters/%04d.html", i), textOf("old", i))
	}
	check(t, zw.Close())
	file := filepath.Join(t.TempDir(), "old.zip")
	check(t, os.WriteFile(file, buf.Bytes(), 0o644))

	a := openTest(t, t.TempDir(), true)
	info, err := a.InspectBackup(file)
	check(t, err)
	if !info.NovelsOnly || info.NewHere != 1 {
		t.Errorf("inspect = %+v", info)
	}
	_, err = a.Restore(file, RestoreOptions{Settings: true})
	check(t, err)
	b, err := a.store.Load("old")
	check(t, err)
	r := a.store.Reading("old")
	if b.Schema != library.Schema || !b.KeepUp || b.NewCount() != 1 || !r.HasRead(1) || r.HasRead(2) || r.Chapter != 2 {
		t.Errorf("book: schema %d keepUp %v new %d; reading %+v", b.Schema, b.KeepUp, b.NewCount(), r)
	}
	if text, _ := a.store.ReadChapter("old", 3); text != textOf("old", 3) || a.GetSettings().Theme != "dark" {
		t.Errorf("chapter 3 = %q, theme %s", text, a.GetSettings().Theme)
	}
}

// Bad files are refused, and nothing changes.
func TestBadBackupsChangeNothing(t *testing.T) {
	src := openTest(t, t.TempDir(), true)
	addBook(t, src.store, "alpha", "https://example.com/alpha", 4, 4)
	addSeries(t, src.manga.Store(), "comic", 2, 2)
	good := filepath.Join(t.TempDir(), "good.zip")
	_, err := src.Backup(good, BackupOptions{})
	check(t, err)
	whole, err := os.ReadFile(good)
	check(t, err)

	rebuild := func(change func(name string, data []byte) (string, []byte)) []byte {
		zr, err := zip.NewReader(bytes.NewReader(whole), int64(len(whole)))
		check(t, err)
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, f := range zr.File {
			rc, err := f.Open()
			check(t, err)
			data, err := io.ReadAll(rc)
			check(t, err)
			rc.Close()
			name, data := change(f.Name, data)
			if name == "" {
				continue
			}
			w, err := zw.Create(name)
			check(t, err)
			_, err = w.Write(data)
			check(t, err)
		}
		check(t, zw.Close())
		return buf.Bytes()
	}
	rename := func(from, to string) func(string, []byte) (string, []byte) {
		return func(n string, d []byte) (string, []byte) {
			if n == from {
				n = to
			}
			return n, d
		}
	}
	// One byte of a page changed, as on a failing disk. (Pages are stored
	// as they are, so the text can be found.)
	flipped := bytes.Replace(whole, []byte("comic 2 page 1"), []byte("comic 2 pagf 1"), 1)
	if bytes.Equal(flipped, whole) {
		t.Fatal("couldn't damage the backup")
	}
	bad := map[string][]byte{
		"cut short":      whole[:len(whole)*2/3],
		"a changed byte": flipped,
		"not a zip":      []byte("hello"),
		"no manifest":    rebuild(rename("manifest.json", "")),
		"another program": rebuild(func(n string, d []byte) (string, []byte) {
			return n, bytes.ReplaceAll(d, []byte(`"app":"NovelArchiver"`), []byte(`"app":"Other"`))
		}),
		"a newer version": rebuild(func(n string, d []byte) (string, []byte) {
			return n, bytes.ReplaceAll(d, []byte(`"version":2`), []byte(`"version":3`))
		}),
		"book missing":   rebuild(rename("library/alpha/book.json", "")),
		"series missing": rebuild(rename("manga/comic/series.json", "")),
		"novel missing": rebuild(func(n string, d []byte) (string, []byte) {
			if strings.HasPrefix(n, "library/alpha/") {
				n = ""
			}
			return n, d
		}),
		"damaged book": rebuild(func(n string, d []byte) (string, []byte) {
			if n == "library/alpha/book.json" {
				d = d[:len(d)/2]
			}
			return n, d
		}),
	}
	for _, n := range []string{"../evil.html", "library/alpha/../../evil.html", "/evil.html", `library\alpha\evil.html`, "C:/evil.html", "library/alpha/Book.json"} {
		bad["file name "+n] = rebuild(rename("library/alpha/chapters/0002.html", n))
	}

	dir := t.TempDir()
	dst := openTest(t, dir, true)
	addBook(t, dst.store, "alpha", "https://example.com/alpha", 4, 1)
	addSeries(t, dst.manga.Store(), "comic", 2, 1)
	addBook(t, dst.store, "mine", "https://example.com/mine", 2, 2)
	before := files(t, roots(dst)...)
	leftovers := func() bool {
		return exists(filepath.Join(dir, "restore")) || exists(filepath.Join(dir, "manga", "restore-manga")) || exists(dst.restoreList())
	}
	for what, data := range bad {
		file := filepath.Join(t.TempDir(), "bad.zip")
		check(t, os.WriteFile(file, data, 0o644))
		if res, err := dst.Restore(file, RestoreOptions{Settings: true}); err == nil {
			t.Errorf("%s: it was restored: %+v", what, res)
		}
		if after := files(t, roots(dst)...); !reflect.DeepEqual(after, before) || leftovers() {
			t.Errorf("%s: something changed or was left behind", what)
			before = after
		}
	}

	// Stopped part way, like a failure: nothing changes, and it can be
	// done again.
	dst.Emit = func(ev string, _ any) {
		if ev == "backup" {
			dst.StopBackup()
		}
	}
	if _, err := dst.Restore(good, RestoreOptions{}); err == nil {
		t.Error("a stopped restore should say so")
	}
	if after := files(t, roots(dst)...); !reflect.DeepEqual(after, before) || leftovers() {
		t.Error("a stopped restore changed something or left something behind")
	}
	dst.Emit = nil
	if res, err := dst.Restore(good, RestoreOptions{}); err != nil || res.Chapters != 4 {
		t.Errorf("restoring after that: %+v, %v", res, err)
	}

	// A failed or stopped backup leaves the old file alone.
	src.Emit = func(ev string, _ any) {
		if ev == "backup" {
			src.StopBackup()
		}
	}
	if _, err := src.Backup(good, BackupOptions{}); err == nil {
		t.Error("a stopped backup should say so")
	}
	src.Emit = nil
	if now, _ := os.ReadFile(good); !bytes.Equal(now, whole) || exists(good+".part") {
		t.Error("a stopped backup changed the old one, or left its own")
	}
}

// Wherever a restore is cut off, the next start puts everything back.
func TestCutOffRestoreIsUndone(t *testing.T) {
	src := openTest(t, t.TempDir(), true)
	addBook(t, src.store, "alpha", "https://example.com/alpha", 5, 5)
	addBook(t, src.store, "new", "https://example.com/new", 2, 2)
	addSeries(t, src.manga.Store(), "comic", 3, 3)
	check(t, src.store.WriteFile("alpha", "cover.png", []byte("cover")))
	file := filepath.Join(t.TempDir(), "backup.zip")
	_, err := src.Backup(file, BackupOptions{})
	check(t, err)

	dir := t.TempDir()
	make1 := openTest(t, dir, true)
	addBook(t, make1.store, "alpha", "https://example.com/alpha", 5, 2)
	addSeries(t, make1.manga.Store(), "comic", 3, 1)
	check(t, make1.store.SetReading("alpha", 2))
	make1.Shutdown()
	lib, comics := filepath.Join(dir, "library"), filepath.Join(dir, "manga", "library")
	before := files(t, lib, comics)

	// How many single moves a whole restore makes.
	moves := 0
	for cutAt := 0; ; cutAt++ {
		a := openTest(t, dir, true)
		count := 0
		testMove = func(from, to string) error {
			if count == cutAt {
				panic("cut off here")
			}
			count++
			return nil
		}
		finished := func() (ok bool) {
			defer func() { recover() }()
			_, err := a.Restore(file, RestoreOptions{})
			return err == nil
		}()
		testMove = nil
		if finished {
			moves = count
			break
		}
		if !exists(a.restoreList()) {
			t.Fatalf("cut off at move %d: there's nothing to undo it with", cutAt)
		}
		// The process is gone; a new one starts.
		openTest(t, dir, true)
		if after := files(t, lib, comics); !reflect.DeepEqual(after, before) {
			t.Fatalf("cut off at move %d: not everything was put back", cutAt)
		}
		if exists(filepath.Join(dir, "restore.json")) || exists(filepath.Join(dir, "restore")) || exists(filepath.Join(dir, "manga", "restore-manga")) {
			t.Fatalf("cut off at move %d: the restore's own files are still there", cutAt)
		}
	}
	if moves < 10 {
		t.Errorf("only %d moves were tested", moves)
	}
	after := files(t, lib, comics)
	if len(after) <= len(before) {
		t.Error("the last one should have been restored")
	}

	// If it can't be put back yet, nothing uses the library, and what was
	// set aside is kept until it can.
	list := []change{{From: filepath.Join(dir, "gone"), To: filepath.Join(lib, "alpha", "book.json"), Old: filepath.Join(dir, "restore", "old", "0")}}
	data, _ := json.Marshal(list)
	check(t, os.MkdirAll(filepath.Join(dir, "restore", "old"), 0o755), os.WriteFile(list[0].Old, []byte("the original"), 0o644),
		os.WriteFile(filepath.Join(dir, "restore.json"), data, 0o644))
	testMove = func(from, to string) error { return os.ErrPermission }
	locked := New(lib)
	testMove = nil
	if locked.ready() == nil {
		t.Error("the library must not be used half restored")
	}
	if kept, _ := os.ReadFile(list[0].Old); string(kept) != "the original" {
		t.Error("the original was lost")
	}
	openTest(t, dir, true)
	if now, _ := os.ReadFile(list[0].To); string(now) != "the original" {
		t.Errorf("it should have been put back: %q", now)
	}
}
