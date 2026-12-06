package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"novelarchiver/internal/library"
	"novelarchiver/internal/manga"
)

// T15: upgrades a COPY of a real library and checks that nothing is lost
// and nothing starts downloading. Never point it at the real one: it writes.
//
//	INKSHELFS_COPY=<folder with library/ and manga/library/> go test ./internal/service -run UpgradeRealLibrary -v
func TestUpgradeRealLibrary(t *testing.T) {
	dir := os.Getenv("INKSHELFS_COPY")
	if dir == "" {
		t.Skip("set INKSHELFS_COPY to a copy of a library")
	}
	if cfg, err := os.UserConfigDir(); err == nil && strings.HasPrefix(strings.ToLower(filepath.Clean(dir)), strings.ToLower(cfg)+string(os.PathSeparator)) {
		t.Fatal("that's the real library; use a copy")
	}
	lib, comics := filepath.Join(dir, "library"), filepath.Join(dir, "manga", "library")
	// What the version before this one saved, read without this version's
	// code.
	type oldChapter struct {
		Number int
		Key    int
		URL    string
		Title  string
		State  string
	}
	type oldBook struct {
		Title    string
		Chapters []oldChapter
		ReadKey  int
		ReadPage int
	}
	read := func(path string, v any) bool {
		data, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(data, v) == nil
	}
	novels, series, places := map[string]oldBook{}, map[string]oldBook{}, map[string]int{}
	entries, _ := os.ReadDir(lib)
	for _, e := range entries {
		var b oldBook
		if e.IsDir() && read(filepath.Join(lib, e.Name(), "book.json"), &b) {
			novels[e.Name()] = b
			var r struct{ Chapter int }
			read(filepath.Join(lib, e.Name(), "reading.json"), &r)
			places[e.Name()] = r.Chapter
		}
	}
	entries, _ = os.ReadDir(comics)
	for _, e := range entries {
		var b oldBook
		if e.IsDir() && read(filepath.Join(comics, e.Name(), "series.json"), &b) {
			series[e.Name()] = b
		}
	}
	if len(novels)+len(series) == 0 {
		t.Fatal("no books found there")
	}
	// Everything except the files the upgrade rewrites.
	content := func() map[string]string {
		out := files(t, lib, comics)
		for f := range out {
			switch filepath.Base(f) {
			case "book.json", "reading.json", "series.json", "audio-cache.json":
				delete(out, f)
			}
		}
		return out
	}
	before := content()

	for run := 1; run <= 2; run++ {
		a := openTest(t, dir, true)
		m, ok := a.manga, a.manga != nil
		if !ok {
			t.Fatal("manga didn't open")
		}
		m.AddLeftovers()
		a.StartJobs()
		time.Sleep(300 * time.Millisecond)
		if s := a.GetJobs(); len(s.Jobs) != 0 {
			t.Errorf("run %d: something started by itself: %+v", run, s.Jobs)
		}
		if a.GetSettings().UpdateOnOpen || m.GetSettings().CheckOnOpen {
			t.Errorf("run %d: checking on open was turned on", run)
		}
		for slug, old := range novels {
			b, err := a.store.Load(slug)
			if err != nil {
				t.Errorf("%s: %v", slug, err)
				continue
			}
			r := a.store.Reading(slug)
			if b.Schema != library.Schema || b.Title != old.Title || len(b.Chapters) != len(old.Chapters) || b.WantedCount() != 0 || r.Chapter != places[slug] {
				t.Errorf("%s: schema %d, %d of %d chapters, %d waiting, at %d (was %d)", slug, b.Schema, len(b.Chapters), len(old.Chapters), b.WantedCount(), r.Chapter, places[slug])
				continue
			}
			saved := 0
			for i, c := range b.Chapters {
				o := old.Chapters[i]
				if c.Number != o.Number || c.URL != o.URL || c.Title != o.Title || c.State != o.State || c.ID() != o.Number {
					t.Errorf("%s: chapter %d changed: %+v, was %+v", slug, o.Number, c, o)
					break
				}
				if c.State == library.StateOK {
					saved++
					if _, err := a.store.ReadChapter(slug, c.Number); err != nil {
						t.Errorf("%s: chapter %d can't be read: %v", slug, c.Number, err)
						break
					}
				}
				if want := r.Chapter > 0 && (c.Number < r.Chapter || c.Number == r.Chapter && i == len(b.Chapters)-1); r.HasRead(c.ID()) != want {
					t.Errorf("%s: chapter %d read = %v", slug, c.Number, !want)
					break
				}
			}
			t.Logf("run %d: novel %q: %d chapters, %d saved, at %d, %d read, keep up to date %v", run, b.Title, len(b.Chapters), saved, r.Chapter, len(r.Read), b.KeepUp)
		}
		for slug, old := range series {
			b, err := m.Store().Load(slug)
			if err != nil {
				t.Errorf("%s: %v", slug, err)
				continue
			}
			if b.Schema != manga.Schema || len(b.Chapters) != len(old.Chapters) || b.WantedCount() != 0 || b.ReadKey != old.ReadKey || b.ReadPage != old.ReadPage {
				t.Errorf("%s: schema %d, %d of %d chapters, %d waiting, at %d/%d", slug, b.Schema, len(b.Chapters), len(old.Chapters), b.WantedCount(), b.ReadKey, b.ReadPage)
				continue
			}
			saved := 0
			for i, c := range b.Chapters {
				o := old.Chapters[i]
				if c.Key != o.Key || c.URL != o.URL || c.State != o.State {
					t.Errorf("%s: chapter %d changed: %+v, was %+v", slug, o.Number, c, o)
					break
				}
				if c.State == manga.StateOK {
					saved++
					if pages, _ := m.Store().PageFiles(slug, c.Key); len(pages) != c.Pages {
						t.Errorf("%s: chapter %d has %d of %d pages", slug, c.Number, len(pages), c.Pages)
					}
				}
			}
			t.Logf("run %d: manga %q: %d chapters, %d saved, keep up to date %v", run, b.Title, len(b.Chapters), saved, b.KeepUp)
		}
		a.Shutdown()
	}
	after := content()
	for f, h := range before {
		if after[f] != h {
			t.Errorf("%s changed or is gone", f)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files, were %d", len(after), len(before))
	}
	t.Logf("%d chapter, image and cover files are exactly as they were", len(before))
}
