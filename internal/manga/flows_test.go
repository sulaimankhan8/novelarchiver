package manga

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"novelarchiver/internal/jobs"
)

// The manga part of the logic tests in docs/design/flows.md, against a small
// real web server that records every chapter it's asked for.

const png = "\x89PNG\r\n\x1a\n"

type comicSite struct {
	srv   *httptest.Server
	mu    sync.Mutex
	list  []string
	pages map[string]int // pages in each chapter (3 unless set)
	bad   map[string]bool
	asked []string
}

func (c *comicSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/read/")
	switch {
	case r.URL.Path == "/comic/1":
		fmt.Fprint(w, "<html><body><h1>A Comic</h1><div id=list>")
		for _, n := range c.list {
			fmt.Fprintf(w, `<a href="/read/%s">%s</a>`, n, n)
		}
		fmt.Fprint(w, "</div></body></html>")
	case name != r.URL.Path:
		c.asked = append(c.asked, name)
		if c.bad[name] {
			http.NotFound(w, r)
			return
		}
		n := 3
		if v, ok := c.pages[name]; ok {
			n = v
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(w, `<img class=page src="/img/%s/%d.png">`, name, i)
		}
	default:
		fmt.Fprint(w, png+r.URL.Path+strings.Repeat(".", 200))
	}
}

func (c *comicSite) set(f func()) { c.mu.Lock(); f(); c.mu.Unlock() }

func (c *comicSite) took() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.asked
	c.asked = nil
	return out
}

func newComics(t *testing.T) (*Service, *comicSite) {
	t.Helper()
	site := &comicSite{pages: map[string]int{}, bad: map[string]bool{}}
	site.srv = httptest.NewServer(site)
	t.Cleanup(site.srv.Close)
	dir := t.TempDir()
	profile := `{"sites":[{"id":"testcomics","name":"Test Comics","type":"Manga","home":"` + site.srv.URL + `","domains":["127.0.0.1"],
		"status":"tested","seriesUrl":"^http://127\\.0\\.0\\.1:\\d+/comic/(?<id>\\d+)$","chapterUrl":"^http://127\\.0\\.0\\.1:\\d+/read/(?<cid>.+)$",
		"series":{"title":"h1"},"chapters":{"items":"#list a","order":"oldest-first"},"pages":{"images":"img.page@src"}}]}`
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sites", "test.json"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(filepath.Join(dir, "library"), ServiceOptions{NoBrowser: true})
	if err != nil {
		t.Fatal(err)
	}
	s.eng.HTTP, s.eng.Images = NewClient(4, time.Millisecond), NewClient(6, time.Millisecond)
	t.Cleanup(s.Shutdown)
	return s, site
}

func idle(t *testing.T, s *Service) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		busy := false
		for _, j := range s.jobs.Snapshot().Jobs {
			busy = busy || j.State == jobs.Waiting || j.State == jobs.Running
		}
		if !busy {
			return
		}
	}
	t.Fatalf("still busy: %+v", s.jobs.Snapshot().Jobs)
}

func series(t *testing.T, s *Service, slug string) *Book {
	t.Helper()
	b, err := s.store.Load(slug)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func chapters(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("c%d", i))
	}
	return out
}

func check(t *testing.T, s *Service, slug string) {
	t.Helper()
	if err := s.CheckUpdates(slug); err != nil {
		t.Fatal(err)
	}
	idle(t, s)
}

func find(b *Book, name string) *Chapter {
	for i := range b.Chapters {
		if strings.HasSuffix(b.Chapters[i].URL, "/read/"+name) {
			return &b.Chapters[i]
		}
	}
	return &Chapter{}
}

func TestMangaCheckGetsOnlyNewChapters(t *testing.T) {
	s, site := newComics(t)
	site.set(func() { site.list = chapters(1, 10) })
	slug, err := s.AddByURL(site.srv.URL+"/comic/1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	idle(t, s)
	if ok, _, _, _ := series(t, s, slug).Counts(); ok != 10 || !series(t, s, slug).KeepUp {
		t.Fatalf("saved %d, keepUp %v", ok, series(t, s, slug).KeepUp)
	}
	if f := s.jobs.Snapshot().Finished; len(f) != 1 || f[0].Data.(DownloadResult).Saved != 10 {
		t.Errorf("finished = %+v", f)
	}

	// Two deleted, one new at the end and one new in front.
	b := series(t, s, slug)
	if _, err := s.FreeKeys(slug, []int{find(b, "c2").Key, find(b, "c3").Key}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.SetReading(slug, find(b, "c5").Key, 1), s.MarkRead(slug, []int{find(b, "c1").Key}, true)); err != nil {
		t.Fatal(err)
	}
	site.took()
	site.set(func() { site.list = append([]string{"c0"}, chapters(1, 11)...) })
	check(t, s, slug)
	if got := site.took(); len(got) != 2 || got[0]+got[1] != "c0c11" && got[0]+got[1] != "c11c0" {
		t.Errorf("asked for %v, want only c0 and c11", got)
	}
	b = series(t, s, slug)
	if b.NewCount() != 2 || !find(b, "c11").New || find(b, "c2").State != StatePending || find(b, "c1").Number != 2 {
		t.Errorf("new %d, c2 %q, c1 is number %d", b.NewCount(), find(b, "c2").State, find(b, "c1").Number)
	}
	v, err := s.Chapter(slug, b.ReadKey)
	if err != nil || v.Title != "c5" || v.ReadPage != 1 {
		t.Errorf("place = %+v, %v", v, err)
	}

	// Opening an older chapter, and another check, leave the labels alone.
	if err := s.SetReading(slug, find(b, "c4").Key, 0); err != nil {
		t.Fatal(err)
	}
	check(t, s, slug)
	if n := series(t, s, slug).NewCount(); n != 2 {
		t.Errorf("new = %d after opening an older chapter and checking again", n)
	}

	// A chapter the site takes down is kept where it was.
	site.set(func() { site.list = append([]string{"c0"}, append(chapters(1, 5), chapters(7, 11)...)...) })
	check(t, s, slug)
	b = series(t, s, slug)
	if c := find(b, "c6"); !c.Removed || c.State != StateOK || c.Number != 7 || len(b.Chapters) != 12 {
		t.Errorf("c6 = %+v of %d", c, len(b.Chapters))
	}

	// With Keep up to date off, they're only listed.
	if err := s.SetKeepUp(slug, false); err != nil {
		t.Fatal(err)
	}
	site.took()
	site.set(func() { site.list = append(site.list, "c12") })
	check(t, s, slug)
	if got, c := site.took(), find(series(t, s, slug), "c12"); len(got) != 0 || !c.New || c.State != StatePending {
		t.Errorf("asked for %v, c12 = %+v", got, c)
	}

	// An empty or short list changes nothing.
	before := series(t, s, slug)
	for _, list := range [][]string{{}, {"c1", "c2"}, chapters(50, 62)} {
		site.set(func() { site.list = list })
		check(t, s, slug)
		after := series(t, s, slug)
		if !reflect.DeepEqual(after.Chapters, before.Chapters) {
			t.Errorf("the list %v changed the series", list)
		}
	}
}

func TestMangaDownloadsCarryOnAndKeepGoodCopies(t *testing.T) {
	s, site := newComics(t)
	site.set(func() { site.list = chapters(1, 6); site.bad["c4"] = true })
	slug, err := s.AddByURL(site.srv.URL+"/comic/1", 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	idle(t, s)
	b := series(t, s, slug)
	if ok, failed, pending, _ := b.Counts(); ok != 3 || failed != 1 || pending != 2 || b.KeepUp || b.WantedCount() != 0 {
		t.Fatalf("ok %d failed %d pending %d keepUp %v waiting %d", ok, failed, pending, b.KeepUp, b.WantedCount())
	}

	// A check tries what failed again, and nothing else.
	site.took()
	site.set(func() { site.bad = map[string]bool{} })
	check(t, s, slug)
	if got := site.took(); !reflect.DeepEqual(got, []string{"c4"}) {
		t.Errorf("asked for %v, want c4", got)
	}

	// Opening one saves just that one.
	if _, err := s.OpenChapter(slug, find(b, "c6").Key, false); err != nil {
		t.Fatal(err)
	}
	idle(t, s)
	if got := site.took(); !reflect.DeepEqual(got, []string{"c6"}) || find(series(t, s, slug), "c5").State != StatePending {
		t.Errorf("opening c6 asked for %v", got)
	}

	// Left waiting with no job (the app was closed): it gets one again.
	if _, err := s.update(slug, func(b *Book) error { find(b, "c5").Wanted = true; return nil }); err != nil {
		t.Fatal(err)
	}
	s.AddLeftovers()
	idle(t, s)
	if got := site.took(); !reflect.DeepEqual(got, []string{"c5"}) {
		t.Errorf("leftovers: asked for %v", got)
	}

	// Cancelled: what hasn't started no longer waits.
	hold := s.jobs.Hold()
	b = series(t, s, slug)
	if _, err := s.FreeKeys(slug, []int{find(b, "c1").Key}); err != nil {
		t.Fatal(err)
	}
	if err := s.Download(slug, 0, 0); err != nil {
		t.Fatal(err)
	}
	for _, j := range s.jobs.Snapshot().Jobs {
		s.jobs.Cancel(j.ID)
	}
	hold()
	idle(t, s)
	if got := site.took(); len(got) != 0 || series(t, s, slug).WantedCount() != 0 {
		t.Errorf("after cancelling: asked for %v, waiting %d", got, series(t, s, slug).WantedCount())
	}

	// Downloading everything again: a copy with under half the pages, or
	// one that fails, doesn't replace ours.
	site.set(func() { site.pages["c2"] = 1; site.pages["c3"] = 5; site.bad["c4"] = true })
	if err := s.Redownload(slug); err != nil {
		t.Fatal(err)
	}
	idle(t, s)
	b = series(t, s, slug)
	for name, want := range map[string]int{"c1": 3, "c2": 3, "c3": 5, "c4": 3} {
		c := find(b, name)
		files, _ := s.store.PageFiles(slug, c.Key)
		if c.State != StateOK || c.Pages != want || len(files) != want {
			t.Errorf("%s: %q, %d pages, %d files; want %d", name, c.State, c.Pages, len(files), want)
		}
	}
	s.jobs.Drop(Media, slug)
	if err := s.DeleteSeries(slug); err != nil {
		t.Fatal(err)
	}
}

func TestMangaPlaceMarksAndMode(t *testing.T) {
	s, _ := newComics(t)
	b := &Book{Slug: "x", Title: "X", Schema: Schema}
	for i := 1; i <= 30; i++ {
		b.Chapters = append(b.Chapters, Chapter{Key: 100 + i, Number: i, URL: fmt.Sprintf("https://x.test/%d", i), State: StateOK, New: i > 27})
	}
	if err := s.store.Save(b); err != nil {
		t.Fatal(err)
	}
	read := func(key, page int) {
		t.Helper()
		if err := s.SetReading("x", key, page); err != nil {
			t.Fatal(err)
		}
	}
	read(105, 0)
	read(105, 9)
	read(128, 0) // a jump
	read(129, 0)
	b = series(t, s, "x")
	if b.Back == nil || *b.Back != (Place{105, 9}) || b.ReadKey != 129 || b.NewCount() != 1 {
		t.Fatalf("back %+v, at %d, new %d", b.Back, b.ReadKey, b.NewCount())
	}
	for _, c := range b.Chapters {
		if c.Read {
			t.Errorf("chapter %d was marked read by jumping", c.Number)
		}
	}
	if key, err := s.GoBack("x"); key != 105 || err != nil {
		t.Fatal(key, err)
	}
	if b = series(t, s, "x"); b.ReadKey != 105 || b.ReadPage != 9 || b.Back != nil {
		t.Errorf("after going back: %d page %d", b.ReadKey, b.ReadPage)
	}
	if err := s.MarkRead("x", []int{105, 130}, true); err != nil {
		t.Fatal(err)
	}
	items, err := s.Library()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if it := items[0]; it.ReadCount != 2 || it.NewChapters != 0 || it.NextKey != 106 || it.Finished {
		t.Errorf("item = %+v", it)
	}
	for _, mode := range []string{"strip", "rtl", "ltr", "spread", ""} {
		if err := s.SetReadMode("x", mode); err != nil || series(t, s, "x").ReadMode != mode {
			t.Errorf("mode %q: %v, saved %q", mode, err, series(t, s, "x").ReadMode)
		}
	}
	if s.SetReadMode("x", "sideways") == nil {
		t.Error("an unknown mode must be refused")
	}
}

func TestMangaMigration(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	st, err := OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(slug string, saved int) {
		b := &Book{Slug: slug, Title: slug, ReadKey: 4, ReadPage: 2, NewChapters: 3}
		for i := 1; i <= 10; i++ {
			c := Chapter{Key: i, Number: i, URL: fmt.Sprint(i)}
			if i <= saved {
				c.State = StateOK
			}
			b.Chapters = append(b.Chapters, c)
		}
		if err := st.Save(b); err != nil {
			t.Fatal(err)
		}
	}
	mk("all", 10)
	mk("some", 5)
	// The app was closed while chapter 1's pages were being replaced, and
	// after chapter 2's were.
	for _, d := range []string{"00001.old", "00002", "00002.old"} {
		if err := os.MkdirAll(filepath.Join(st.Dir("all"), "ch", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		s, err := NewService(root, ServiceOptions{NoBrowser: true})
		if err != nil {
			t.Fatal(err)
		}
		if s.GetSettings().CheckOnOpen {
			t.Error("checking on open must stay off for someone who already has manga")
		}
		for slug, keepUp := range map[string]bool{"all": true, "some": false} {
			b := series(t, s, slug)
			if b.KeepUp != keepUp || b.WantedCount() != 0 || b.Schema != Schema || b.ReadKey != 4 || b.ReadPage != 2 || b.NewCount() != 3 {
				t.Errorf("%s: keepUp %v waiting %d new %d at %d/%d", slug, b.KeepUp, b.WantedCount(), b.NewCount(), b.ReadKey, b.ReadPage)
			}
			for _, c := range b.Chapters {
				if c.Read != (c.Number < 4) || c.New != (c.Number > 7) {
					t.Errorf("%s: chapter %d read %v new %v", slug, c.Number, c.Read, c.New)
				}
			}
		}
		s.Shutdown()
	}
	for d, want := range map[string]bool{"00001": true, "00001.old": false, "00002": true, "00002.old": false} {
		if _, err := os.Stat(filepath.Join(st.Dir("all"), "ch", d)); (err == nil) != want {
			t.Errorf("%s exists = %v", d, err == nil)
		}
	}
	// Auto-download off before means Keep up to date off now.
	mk("later", 10)
	if err := os.WriteFile(filepath.Join(filepath.Dir(root), "settings.json"), []byte(`{"autoDownloadNew":false,"chapterWorkers":2,"pageWorkers":4}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(root, ServiceOptions{NoBrowser: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	if series(t, s, "later").KeepUp {
		t.Error("keepUp should be off")
	}
}
