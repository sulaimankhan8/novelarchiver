package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/fetch"
	"novelarchiver/internal/jobs"
	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// The logic tests in docs/design/flows.md that need the whole service: its job
// list, restarts and the rest. They use two made-up sites that record every
// page they're asked for.

const testSites = `{"sites":[
 {"id":"tales","name":"Tales","domains":["tales.test"],"status":"verified","fetchMode":"http",
  "input":{"novelUrl":"^https?://tales\\.test/(?<slug>[a-z0-9-]+)/?$","chapterUrl":"^https?://tales\\.test/(?<slug>[a-z0-9-]+)/(?<ch>c[0-9]+)$","novelFromChapter":"a.up@href"},
  "novel":{"title":"h1","author":".by","status":".status"},"toc":{"strategy":"inline","items":"#list a"},
  "chapter":{"content":"#text","next":"a.next@href"}},
 {"id":"yarns","name":"Yarns","domains":["yarns.test"],"status":"verified","fetchMode":"http",
  "input":{"novelUrl":"^https?://yarns\\.test/(?<slug>[a-z0-9-]+)/?$","chapterUrl":"^https?://yarns\\.test/(?<slug>[a-z0-9-]+)/(?<ch>c[0-9]+)$","novelFromChapter":"a.up@href"},
  "novel":{"title":"h1","author":".by","status":".status"},"toc":{"strategy":"inline","items":"#list a"},
  "chapter":{"content":"#text","next":"a.next@href"}}]}`

type web struct {
	mu     sync.Mutex
	novels map[string]int    // "tales.test/a" -> chapters
	status map[string]string // ...-> status
	check  map[string]bool   // hosts that want a human check
	down   map[string]bool
	asked  []string
	hold   chan struct{} // when set, chapters wait for it to be closed
}

func newWeb() *web {
	return &web{novels: map[string]int{}, status: map[string]string{}, check: map[string]bool{}, down: map[string]bool{}}
}

func (w *web) set(f func()) { w.mu.Lock(); f(); w.mu.Unlock() }

// chapters returns the chapters asked for since the last call, and lists
// how many novel pages.
func (w *web) took() (chapters []string, lists int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, a := range w.asked {
		if strings.Count(a, "/") == 2 {
			chapters = append(chapters, a)
		} else {
			lists++
		}
	}
	w.asked = nil
	return
}

func (w *web) Get(ctx context.Context, u, _ string) (*fetch.Page, error) {
	p := strings.TrimRight(strings.TrimPrefix(u, "https://"), "/")
	parts := strings.Split(p, "/")
	w.mu.Lock()
	w.asked = append(w.asked, p)
	n, ok := w.novels[strings.Join(parts[:min(2, len(parts))], "/")]
	status, check, down, hold := w.status[p], w.check[parts[0]], w.down[parts[0]], w.hold
	w.mu.Unlock()
	switch {
	case check:
		return nil, &fetch.CheckError{URL: u}
	case down:
		return nil, &fetch.HTTPError{Status: 503, URL: u}
	case !ok:
		return nil, &fetch.HTTPError{Status: 404, URL: u}
	}
	var b strings.Builder
	if len(parts) == 2 {
		fmt.Fprintf(&b, `<h1>Book %s</h1><p class="by">Pen Name</p><p class="status">%s</p><div id="list">`, parts[1], status)
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, `<a href="/%s/c%d">Chapter %d: Part %d of it</a>`, parts[1], i, i, i)
		}
		b.WriteString("</div>")
	} else {
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		fmt.Fprintf(&b, `<a class="up" href="/%s">up</a><div id="text"><p>%s</p></div>`, parts[1], strings.Repeat("The text of "+p+". ", 20))
	}
	return &fetch.Page{URL: u, Status: 200, Body: []byte("<html><body>" + b.String() + "</body></html>"), Header: http.Header{}}, nil
}

// start opens the app in dir, as a new run of it would.
func start(t *testing.T, dir string, w *web) *Service {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sites", "test.json"), []byte(testSites), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(filepath.Join(dir, "library"))
	if err := a.ready(); err != nil {
		t.Fatal(err)
	}
	a.engine.HTTP, a.arch.Files = w, w
	a.arch.Online = func() bool { return true }
	a.jobs.Online = func() bool { return true }
	t.Cleanup(a.Shutdown)
	return a
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting for: " + what)
}

func (a *Service) state(kind, slug string) string {
	for _, j := range a.GetJobs().Jobs {
		if j.Slug == slug && j.Kind == kind {
			return j.State
		}
	}
	return ""
}

func idle(t *testing.T, a *Service) {
	t.Helper()
	until(t, "all jobs to end", func() bool {
		for _, j := range a.GetJobs().Jobs {
			if j.State == jobs.Waiting || j.State == jobs.Running {
				return false
			}
		}
		return true
	})
}

func get(t *testing.T, a *Service, link string, o ScrapeOptions) string {
	t.Helper()
	o.URL, o.SkipImages = link, true
	if _, err := a.DiscoverNovel(link); err != nil {
		t.Fatal(err)
	}
	r, err := a.StartScrape(o)
	if err != nil {
		t.Fatal(err)
	}
	slug, _ := r["slug"].(string)
	if _, err := a.store.Load(slug); err != nil {
		t.Fatalf("it should be in the library straight away: %v", err)
	}
	return slug
}

func book(t *testing.T, a *Service, slug string) *library.Book {
	t.Helper()
	b, err := a.store.Load(slug)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func saved(t *testing.T, a *Service, slug string) int {
	t.Helper()
	ok, _, _, _ := book(t, a, slug).Counts()
	return ok
}

func ask(t *testing.T, _ map[string]any, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// T1, T3 and T4 through the whole app: press "Check for new" and see
// exactly what's asked for.
func TestCheckForNewWholeApp(t *testing.T) {
	w := newWeb()
	w.novels["tales.test/a"] = 60
	a := start(t, t.TempDir(), w)
	var mu sync.Mutex
	var checked []Checked
	a.Emit = func(ev string, data any) {
		if ev == "checked" {
			mu.Lock()
			checked = append(checked, data.(Checked))
			mu.Unlock()
		}
	}
	a.StartJobs()
	slug := get(t, a, "https://tales.test/a", ScrapeOptions{})
	idle(t, a)
	if saved(t, a, slug) != 60 || !book(t, a, slug).KeepUp {
		t.Fatalf("saved %d, keepUp %v", saved(t, a, slug), book(t, a, slug).KeepUp)
	}
	if _, err := a.DeleteChapters(slug, 1, 50); err != nil {
		t.Fatal(err)
	}
	w.took()

	w.set(func() { w.novels["tales.test/a"] = 67 })
	r, err := a.UpdateNovel(slug)
	ask(t, r, err)
	idle(t, a)
	got, lists := w.took()
	if len(got) != 7 || lists != 1 {
		t.Errorf("made %d chapter requests (%v) and read %d lists, want 7 and 1", len(got), got, lists)
	}
	it := a.item(book(t, a, slug))
	if it.NewCount != 7 || it.NewFirst != 61 || it.NewLast != 67 || it.NewSaved != 7 || it.CleanCount != 17 || it.Waiting != 0 {
		t.Errorf("item = %+v", it)
	}
	mu.Lock()
	if len(checked) != 1 || len(checked[0].New) != 7 || checked[0].New[0] != 61 || checked[0].Error != "" {
		t.Errorf("checked = %+v", checked)
	}
	mu.Unlock()

	// Nothing new: one page, no jobs, no results left behind.
	if err := a.JobAction("clearAll", 0); err != nil {
		t.Fatal(err)
	}
	ask(t, r, errors.Join(second(a.UpdateNovel(slug))))
	idle(t, a)
	if got, lists := w.took(); len(got) != 0 || lists != 1 {
		t.Errorf("nothing new, but asked for %v and %d lists", got, lists)
	}
	if s := a.GetJobs(); len(s.Jobs)+len(s.Finished) != 0 {
		t.Errorf("left behind: %+v", s)
	}

	// Check all leaves completed novels alone, and a site that's down is
	// reported without changing anything.
	w.set(func() {
		w.novels["yarns.test/b"] = 3
		w.status["yarns.test/b"] = "Completed"
		w.down["tales.test"] = true
	})
	done := get(t, a, "https://yarns.test/b", ScrapeOptions{EndChapter: 2})
	idle(t, a)
	if book(t, a, done).KeepUp {
		t.Error("only part was asked for, so it isn't kept up to date")
	}
	w.took()
	before := book(t, a, slug)
	res, err := a.CatchUp()
	if err != nil || res["queued"] != 1 || res["skipped"] != 1 {
		t.Errorf("check all = %v, %v", res, err)
	}
	idle(t, a)
	mu.Lock()
	if last := checked[len(checked)-1]; last.Error == "" || last.Slug != slug {
		t.Errorf("last check = %+v", last)
	}
	mu.Unlock()
	if !reflect.DeepEqual(before.Chapters, book(t, a, slug).Chapters) {
		t.Error("a failed check changed the book")
	}
	// At app start: this one was just tried, so not again today.
	if _, err := a.store.Update(slug, func(b *library.Book) error { b.CheckedAt = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	if res, _ := a.UpdateAll(true); res["queued"] != 1 {
		t.Errorf("first start: %v", res)
	}
	idle(t, a)
	if res, _ := a.UpdateAll(true); res["queued"] != 0 {
		t.Errorf("second start: %v", res)
	}
}

func second(_ map[string]any, err error) error { return err }

// T2 and C4: the app is closed (or killed) after some of the new chapters.
func TestRestartCarriesOn(t *testing.T) {
	dir := t.TempDir()
	w := newWeb()
	w.novels["tales.test/a"], w.novels["yarns.test/b"] = 5, 30
	a := start(t, dir, w)
	a.StartJobs()
	slug := get(t, a, "https://tales.test/a", ScrapeOptions{})
	idle(t, a)
	other := get(t, a, "https://yarns.test/b", ScrapeOptions{Concurrency: 1})
	until(t, "some of the other novel", func() bool { return saved(t, a, other) >= 2 })
	for _, j := range a.GetJobs().Jobs {
		if err := a.JobAction("pause", j.ID); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "it to pause", func() bool { return a.state(jobs.Download, other) == jobs.Paused && !a.jobs.Busy(Novel, other) })

	w.set(func() { w.novels["tales.test/a"] = 12; w.hold = make(chan struct{}) })
	ask(t, nil, second(a.UpdateNovel(slug)))
	until(t, "the download to start", func() bool { return a.state(jobs.Download, slug) == jobs.Running })
	// The check adds its download just before it ends. Closed between the
	// two, it would be run again, which reads the list but asks for no
	// more chapters.
	until(t, "the check to end", func() bool { return a.state(jobs.Check, slug) == "" })
	// Three chapters are saved by hand, as if their downloads had ended.
	if _, err := a.store.Update(slug, func(b *library.Book) error {
		for n := 6; n <= 8; n++ {
			c := b.ByNumber(n)
			c.State, c.Wanted = library.StateOK, false
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.Shutdown()
	w.set(func() { w.hold = nil })
	w.took()

	b := start(t, dir, w)
	if bk := book(t, b, slug); bk.NewCount() != 7 || bk.WantedCount() != 4 {
		t.Fatalf("after closing: %d new, %d waiting; want 7 and 4", bk.NewCount(), bk.WantedCount())
	}
	var kept []string
	for _, j := range b.GetJobs().Jobs {
		kept = append(kept, j.Kind+" "+j.Slug+" "+j.State)
	}
	b.StartJobs()
	until(t, "it to carry on by itself", func() bool { return saved(t, b, slug) == 12 })
	idle(t, b)
	got, lists := w.took()
	if len(got) != 4 || lists != 0 {
		t.Errorf("carrying on asked for %v and %d lists, want just the 4 left; the jobs kept were %v", got, lists, kept)
	}
	if book(t, b, slug).NewCount() != 7 {
		t.Error("all 7 should still be New")
	}
	if b.state(jobs.Download, other) != jobs.Paused || saved(t, b, other) >= 30 {
		t.Error("the one you paused must stay paused")
	}
	for _, j := range b.GetJobs().Jobs {
		_ = b.JobAction("resume", j.ID)
	}
	until(t, "the other novel", func() bool { return saved(t, b, other) == 30 })
	idle(t, b)

	// Waiting chapters whose job was lost get one; cancelling a job leaves
	// nothing waiting, so a restart doesn't bring it back.
	b.Shutdown()
	if err := os.Remove(filepath.Join(dir, "jobs.json")); err != nil {
		t.Fatal(err)
	}
	c := start(t, dir, w)
	if _, err := c.store.Update(slug, func(b *library.Book) error {
		b.ByNumber(1).State, b.ByNumber(1).Wanted = library.StatePending, true
		b.ByNumber(2).State = library.StatePending
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.took()
	c.StartJobs()
	until(t, "the lost job", func() bool { return saved(t, c, slug) == 11 })
	idle(t, c)
	if got, _ := w.took(); len(got) != 1 {
		t.Errorf("asked for %v, want only chapter 1", got)
	}
	w.set(func() { w.hold = make(chan struct{}) })
	ask(t, nil, second(c.DownloadChapters(slug, DownloadPick{})))
	until(t, "the download", func() bool { return c.state(jobs.Download, slug) == jobs.Running })
	_ = c.JobAction("cancelAll", 0)
	until(t, "it to be cancelled", func() bool { return len(c.GetJobs().Jobs) == 0 })
	c.Shutdown()
	d := start(t, dir, w)
	d.StartJobs()
	if s := d.GetJobs(); len(s.Jobs) != 0 || book(t, d, slug).WantedCount() != 0 {
		t.Errorf("a cancelled download came back: %+v", s.Jobs)
	}
}

// T10: a check doesn't wait for a long download, on its site or another's.
func TestCheckDuringALongDownload(t *testing.T) {
	w := newWeb()
	w.novels["tales.test/a"], w.novels["tales.test/b"], w.novels["yarns.test/c"] = 3, 400, 3
	a := start(t, t.TempDir(), w)
	a.StartJobs()
	x := get(t, a, "https://tales.test/a", ScrapeOptions{})
	y := get(t, a, "https://yarns.test/c", ScrapeOptions{})
	idle(t, a)
	long := get(t, a, "https://tales.test/b", ScrapeOptions{})
	until(t, "the long download", func() bool { return saved(t, a, long) > 3 })
	w.set(func() { w.novels["tales.test/a"], w.novels["yarns.test/c"] = 4, 4 })
	ask(t, nil, errors.Join(second(a.UpdateNovel(x)), second(a.UpdateNovel(y))))
	until(t, "both checks", func() bool { return len(book(t, a, x).Chapters) == 4 && len(book(t, a, y).Chapters) == 4 })
	until(t, "the other site's new chapter", func() bool { return saved(t, a, y) == 4 })
	if n := saved(t, a, long); n >= 400 {
		t.Fatalf("the long download had already ended (%d)", n)
	}
	// Reading a chapter that isn't saved doesn't wait either, and saves
	// nothing else.
	if _, err := a.DeleteChapters(x, 1, 2); err != nil {
		t.Fatal(err)
	}
	ask(t, nil, second(a.OpenChapter(x, 2, false)))
	until(t, "the opened chapter", func() bool { return book(t, a, x).Chapters[1].State == library.StateOK })
	if book(t, a, x).Chapters[0].State != library.StatePending || saved(t, a, long) >= 400 {
		t.Error("only the opened chapter should have been saved, during the long download")
	}
	ask(t, nil, second(a.DeleteNovel(long)))
	if a.state(jobs.Download, long) != "" {
		t.Error("a removed novel must have no job")
	}
}

// window is a site window where the person completes the check, or not.
type window struct {
	w      *web
	closed bool
}

func (b *window) Get(ctx context.Context, u, r string) (*fetch.Page, error) {
	return b.w.Get(ctx, u, r)
}
func (b *window) Show(string) error { return nil }
func (b *window) Close()            {}
func (b *window) Verify(_ context.Context, u string) error {
	if b.closed {
		return browser.ErrClosed
	}
	b.w.set(func() { b.w.check = map[string]bool{} })
	return nil
}

// F14: a site's check stops the job until the person has completed it.
func TestVerifyThenCarryOn(t *testing.T) {
	dir := t.TempDir()
	w := newWeb()
	w.novels["tales.test/a"] = 10
	a := start(t, dir, w)
	win := &window{w: w, closed: true}
	a.SetBrowser(win)
	a.StartJobs()
	slug := get(t, a, "https://tales.test/a", ScrapeOptions{EndChapter: 5})
	idle(t, a)
	w.set(func() { w.check["tales.test"] = true })
	ask(t, nil, second(a.DownloadChapters(slug, DownloadPick{})))
	until(t, "it to need the person", func() bool { return a.state(jobs.Download, slug) == jobs.Needs })
	if _, failed, _, _ := book(t, a, slug).Counts(); failed != 0 || book(t, a, slug).WantedCount() != 5 {
		t.Error("its chapters should be waiting, not failed")
	}
	url := a.GetJobs().Jobs[0].CheckURL
	if d, err := a.DiscoverNovel("https://tales.test/z"); err != nil || d.CheckURL == "" {
		t.Errorf("a link should ask for the check too: %+v, %v", d, err)
	}

	// Still there after closing the window, and after a restart.
	if ok, err := a.Verify(url); ok || err != nil {
		t.Errorf("closing the window: %v, %v", ok, err)
	}
	a.Shutdown()
	b := start(t, dir, w)
	b.SetBrowser(win)
	b.StartJobs()
	if b.state(jobs.Download, slug) != jobs.Needs {
		t.Fatalf("after a restart: %s", b.state(jobs.Download, slug))
	}
	win.closed = false
	if ok, err := b.Verify(url); !ok || err != nil {
		t.Errorf("completing it: %v, %v", ok, err)
	}
	until(t, "it to carry on", func() bool { return saved(t, b, slug) == 10 })
}

// T9 through the job list, and the result it leaves.
func TestEditsJob(t *testing.T) {
	w := newWeb()
	w.novels["tales.test/a"] = 8
	a := start(t, t.TempDir(), w)
	a.StartJobs()
	slug := get(t, a, "https://tales.test/a", ScrapeOptions{})
	idle(t, a)
	if err := a.store.WriteChapter(slug, 3, "<p>An older version of this chapter, short.</p>"); err != nil {
		t.Fatal(err)
	}
	if err := a.store.WriteChapter(slug, 4, "<p>"+strings.Repeat("A much longer version than the site has now. ", 60)+"</p>"); err != nil {
		t.Fatal(err)
	}
	w.took()
	ask(t, nil, second(a.CheckEdits(slug, 6)))
	idle(t, a)
	if got, _ := w.took(); len(got) != 6 {
		t.Errorf("read %v, want the last 6", got)
	}
	f := a.GetJobs().Finished
	want := EditsSummary{Edited: []int{3}, Kept: []int{4}, Unread: []int{}, Checked: 6}
	if len(f) == 0 || !reflect.DeepEqual(f[0].Data, want) {
		t.Errorf("finished = %+v, want %+v", f, want)
	}
}

// T12 and C1: search and previews recognise novels from other sites.
func TestRecognisesNovelsYouHave(t *testing.T) {
	a := newTestService(t)
	for _, b := range []*library.Book{
		{Slug: "one", Title: "Investing in My Crippled Wife: Every Return Makes Me Stronger", Author: "Peace_in_Chaos", SiteName: "EmpireNovel", URL: "https://e.test/1"},
		{Slug: "two", Title: "Sword of Dawnbreaker", OriginalTitle: "黎明之剑", Author: "Far Pupil", OriginalAuthor: "远瞳", SiteName: "UUKanshu", URL: "https://u.test/2"},
		{Slug: "three", Title: "The Quiet Tower", SiteName: "Wattpad", URL: "https://w.test/3"},
	} {
		if err := a.store.Save(b); err != nil {
			t.Fatal(err)
		}
	}
	hit := func(site, title, author string) source.SearchHit {
		return source.SearchHit{SiteID: site, SiteName: site, Title: title, Author: author, URL: "https://" + site + ".test/" + titleKey(title)}
	}
	groups := groupHits("x", [][]source.SearchHit{{
		hit("s1", "Investing In My Crippled Wife - Every Return Makes Me Stronger", "Peace in Chaos"),
		hit("s1", "黎明之剑", "远瞳"),
		hit("s1", "Quiet Tower", "Someone"),
		hit("s1", "Investing in My Crippled Wife: My Duchess Makes me Overpowered", "Witty_Martian"),
	}, {
		hit("s2", "Investing in my crippled wife: every return makes me stronger", ""),
		hit("s2", "Sword of Dawnbreaker", "Another Writer"),
	}}, nil, normLink)
	a.shelf().markOwned(groups)
	got := map[string]string{}
	for _, g := range groups {
		for _, h := range g.Hits {
			v := "-"
			if h.Owned != nil {
				v = h.Owned.Slug + " " + h.Owned.Match + " " + h.Owned.Site
			}
			got[h.SiteID+" "+h.Title] = v
		}
	}
	want := map[string]string{
		"s1 Investing In My Crippled Wife - Every Return Makes Me Stronger": "one same EmpireNovel",
		"s2 Investing in my crippled wife: every return makes me stronger":  "one maybe EmpireNovel",
		"s1 黎明之剑":        "two same UUKanshu",
		"s1 Quiet Tower": "three maybe Wattpad",
		"s1 Investing in My Crippled Wife: My Duchess Makes me Overpowered": "-",
		"s2 Sword of Dawnbreaker": "-",
	}
	if !reflect.DeepEqual(got, want) {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s, want %s", k, got[k], v)
			}
		}
	}
	for _, g := range groups {
		if strings.HasPrefix(g.Title, "Investing In My Crippled Wife - Every") && (g.Owned == nil || g.Owned.Match != "same") {
			t.Errorf("the group should say it's in the library: %+v", g.Owned)
		}
	}
}

// T13 through the service: the book's jobs are stopped, and it can be
// changed back.
func TestChangeSiteWholeApp(t *testing.T) {
	w := newWeb()
	w.novels["tales.test/a"], w.novels["yarns.test/a"], w.novels["yarns.test/other"] = 20, 25, 20
	a := start(t, t.TempDir(), w)
	a.StartJobs()
	slug := get(t, a, "https://tales.test/a", ScrapeOptions{EndChapter: 10, KeepUp: new(bool)})
	idle(t, a)
	if err := errors.Join(a.SetReading(slug, 7), a.SetLine(slug, 7, 3, 0.5)); err != nil {
		t.Fatal(err)
	}
	w.set(func() { w.hold = make(chan struct{}) })
	ask(t, nil, second(a.DownloadChapters(slug, DownloadPick{})))
	until(t, "the download", func() bool { return a.state(jobs.Download, slug) == jobs.Running })

	if p, err := a.PreviewSiteChange(slug, "https://yarns.test/other"); err != nil || p.Refused == "" {
		t.Errorf("another title must be refused: %+v, %v", p, err)
	}
	p, err := a.PreviewSiteChange(slug, "https://yarns.test/a")
	if err != nil || p.Refused != "" || p.Matched != 20 || p.Extra != 5 || p.PlaceThere != 7 || !p.Busy {
		t.Fatalf("preview = %+v, %v", p, err)
	}
	if b := book(t, a, slug); b.SiteID != "tales" || a.state(jobs.Download, slug) != jobs.Running {
		t.Error("the preview changed something")
	}
	if _, err := a.ChangeSite(slug, "https://yarns.test/a"); err != nil {
		t.Fatal(err)
	}
	w.set(func() { close(w.hold); w.hold = nil })
	idle(t, a)
	b := book(t, a, slug)
	if b.SiteID != "yarns" || saved(t, a, slug) != 10 || len(b.Chapters) != 25 || b.WantedCount() != 0 || len(a.GetJobs().Jobs) != 0 {
		t.Errorf("after: %s, %d saved of %d, %d waiting", b.SiteID, saved(t, a, slug), len(b.Chapters), b.WantedCount())
	}
	if it := a.item(b); it.LastRead != 7 || it.Para != 3 || it.CanGoBack != "Tales" {
		t.Errorf("item = %+v", it)
	}
	w.took()
	ask(t, nil, second(a.OpenChapter(slug, 25, false)))
	idle(t, a)
	if got, _ := w.took(); !reflect.DeepEqual(got, []string{"yarns.test/a/c25"}) {
		t.Errorf("asked for %v", got)
	}
	if err := a.ChangeSiteBack(slug); err != nil {
		t.Fatal(err)
	}
	if b = book(t, a, slug); b.SiteID != "tales" || saved(t, a, slug) != 11 || a.store.Reading(slug).Chapter != 7 {
		t.Errorf("back: %s, %d saved, at %d", b.SiteID, saved(t, a, slug), a.store.Reading(slug).Chapter)
	}
}

func TestCheckOnOpenIsForNewInstallsOnly(t *testing.T) {
	dir := t.TempDir()
	if a := New(filepath.Join(dir, "new", "library")); !a.GetSettings().UpdateOnOpen || !a.GetSettings().KeepUpNew {
		t.Error("a new install should check on open and keep new novels up to date")
	}
	// Someone with a library who never changed a setting.
	root := filepath.Join(dir, "old", "library")
	st, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&library.Book{Slug: "x", Title: "X"}); err != nil {
		t.Fatal(err)
	}
	if New(root).GetSettings().UpdateOnOpen {
		t.Error("it was off for them, and must stay off")
	}
	for saved, want := range map[string]bool{`{"theme":"dark","updateOnOpen":true,"revise":"all"}`: true, `{"theme":"dark"}`: false} {
		if err := os.WriteFile(filepath.Join(dir, "old", "settings.json"), []byte(saved), 0o644); err != nil {
			t.Fatal(err)
		}
		if s := New(root).GetSettings(); s.UpdateOnOpen != want || s.Theme != "dark" || !s.KeepUpNew {
			t.Errorf("with %s: %+v", saved, s)
		}
	}
}
