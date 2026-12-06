package archiver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/library"
	"novelarchiver/internal/sites"
	"novelarchiver/internal/source"
)

// These are the logic tests from docs/design/flows.md (T1–T9) that are about one
// book. They run against a made-up site that records every page it's asked
// for.

const siteURL = "https://stories.test/n"

func link(name string) string { return siteURL + "/" + name }

type testPage struct {
	text string // "" = the page has no chapter text
	next string
	err  error
}

type testSite struct {
	mu    sync.Mutex
	pages map[string]testPage
	asked []string
	// before, when set, runs before each answer.
	before func(u string)
}

func (s *testSite) Get(_ context.Context, u, _ string) (*fetch.Page, error) {
	s.mu.Lock()
	s.asked = append(s.asked, u)
	p, ok := s.pages[u]
	before := s.before
	s.mu.Unlock()
	if before != nil {
		before(u)
	}
	if !ok {
		return nil, &fetch.HTTPError{Status: 404, URL: u}
	}
	if p.err != nil {
		return nil, p.err
	}
	body := "<html><body><article>"
	if p.text != "" {
		body += "<p>" + p.text + "</p>"
	}
	body += "</article>"
	if p.next != "" {
		body += `<a rel="next" href="` + p.next + `">Next chapter</a>`
	}
	return &fetch.Page{URL: u, Status: 200, Body: []byte(body + "</body></html>"), Header: http.Header{}}, nil
}

func (s *testSite) set(u string, p testPage) {
	s.mu.Lock()
	s.pages[u] = p
	s.mu.Unlock()
}

// took returns the pages asked for since the last call.
func (s *testSite) took() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.asked
	s.asked = nil
	return out
}

func textOfChapter(name string) string {
	return strings.Repeat("This is the story told in "+name+", and it goes on for a while. ", 12)
}

func newArchiver(t *testing.T) (*Archiver, *testSite) {
	t.Helper()
	reg, err := sites.Load("")
	if err != nil {
		t.Fatal(err)
	}
	st, err := library.Open(filepath.Join(t.TempDir(), "lib"))
	if err != nil {
		t.Fatal(err)
	}
	site := &testSite{pages: map[string]testPage{}}
	return &Archiver{Store: st, Engine: &source.Engine{Registry: reg, HTTP: site}}, site
}

// novel is the site's current chapter list; names starting with "$" are paid.
func novel(site *testSite, names ...string) *source.Novel {
	n := &source.Novel{SiteID: "generic", SiteName: "Stories", URL: siteURL, Title: "Book", TOCMode: "list"}
	for i, name := range names {
		locked := strings.HasPrefix(name, "$")
		name = strings.TrimPrefix(name, "$")
		n.Chapters = append(n.Chapters, source.ChapterRef{Number: i + 1, Title: fmt.Sprintf("Chapter %d: %s", i+1, name), URL: link(name), Index: i, Locked: locked})
		site.mu.Lock()
		if _, ok := site.pages[link(name)]; !ok {
			site.pages[link(name)] = testPage{text: textOfChapter(name)}
		}
		site.mu.Unlock()
	}
	return n
}

func names(prefix string, from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("%s%d", prefix, i))
	}
	return out
}

// check is what the app does for "Check for new", minus the queue.
func check(t *testing.T, a *Archiver, slug string, n *source.Novel) (*library.Book, *MergeInfo) {
	t.Helper()
	b, info, err := a.Merge(slug, n, AfterCheck)
	if err != nil {
		t.Fatal(err)
	}
	return b, info
}

func get(t *testing.T, a *Archiver, slug string) {
	t.Helper()
	if err := a.Download(context.Background(), slug, Options{SkipImages: true}, func(string, any) {}); err != nil {
		t.Fatal(err)
	}
}

// add puts a novel in the library with the chapters pick asks for saved.
func add(t *testing.T, a *Archiver, n *source.Novel, pick Pick, keepUp bool) string {
	t.Helper()
	b, _, err := a.Merge("", n, func(b *library.Book, _ *MergeInfo) {
		Want(b, pick)
		b.KeepUp = keepUp
	})
	if err != nil {
		t.Fatal(err)
	}
	get(t, a, b.Slug)
	return b.Slug
}

func load(t *testing.T, a *Archiver, slug string) *library.Book {
	t.Helper()
	b, err := a.Store.Load(slug)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// textIs fails unless the chapter with this link holds its own text.
func textIs(t *testing.T, a *Archiver, b *library.Book, name string) {
	t.Helper()
	for _, c := range b.Chapters {
		if c.URL == link(name) {
			got, err := a.Store.ReadChapter(b.Slug, c.Number) // by number, as the reader does
			if err != nil || !strings.Contains(got, "told in "+name+",") {
				t.Errorf("chapter %d should hold the text of %s: %v %.80q", c.Number, name, err, got)
			}
			return
		}
	}
	t.Errorf("no chapter for %s", name)
}

// T1: with 425 chapters saved and 7 added by the site, a check reads the
// list and downloads exactly those 7.
func TestCheckDownloadsOnlyNewChapters(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 425)...), Pick{}, true)
	if ok, _, _, _ := load(t, a, slug).Counts(); ok != 425 {
		t.Fatalf("setup saved %d chapters", ok)
	}
	site.took()

	b, info := check(t, a, slug, novel(site, names("c", 1, 432)...))
	if len(info.New) != 7 || b.NewCount() != 7 {
		t.Fatalf("new = %v, labelled = %d, want 7 listed straight away", info.New, b.NewCount())
	}
	if asked := site.took(); len(asked) != 0 {
		t.Fatalf("merging the list opened %v", asked)
	}
	get(t, a, slug)
	want := map[string]bool{}
	for _, n := range names("c", 426, 432) {
		want[link(n)] = true
	}
	asked := site.took()
	for _, u := range asked {
		if !want[u] {
			t.Errorf("opened %s, which isn't new", u)
		}
	}
	if len(asked) != 7 {
		t.Errorf("made %d requests, want 7", len(asked))
	}
	b = load(t, a, slug)
	if ok, _, _, _ := b.Counts(); ok != 432 || b.NewCount() != 7 || HasWork(b) {
		t.Errorf("saved %d, new %d, work left %v", ok, b.NewCount(), HasWork(b))
	}
}

// T2 (one book's part): stopped after 3 of 7, the 3 are recorded, the 4
// stay waiting, and all 7 stay New. Nothing depends on the job ending well.
func TestStoppedDownloadKeepsItsPlace(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 5)...), Pick{}, true)
	check(t, a, slug, novel(site, names("c", 1, 12)...))
	site.took()

	ctx, cancel := context.WithCancel(context.Background())
	saved := 0
	err := a.Download(ctx, slug, Options{SkipImages: true, Concurrency: 1}, func(ev string, data any) {
		if ev != "chapter" {
			return
		}
		// Already on disk by the time anyone hears about it.
		if c := load(t, a, slug).ByID(data.(ChapterEvent).ID); c.State != library.StateOK {
			t.Errorf("chapter %d was announced before it was recorded", c.Number)
		}
		if saved++; saved == 3 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	b := load(t, a, slug) // as a restarted app sees it
	if ok, failed, _, _ := b.Counts(); ok != 8 || failed != 0 || b.WantedCount() != 4 || b.NewCount() != 7 {
		t.Fatalf("saved %d, failed %d, waiting %d, new %d; want 8 0 4 7", ok, failed, b.WantedCount(), b.NewCount())
	}
	site.took()
	// Another check finds nothing new, and the labels stay.
	if b, info := check(t, a, slug, novel(site, names("c", 1, 12)...)); len(info.New) != 0 || b.NewCount() != 7 || b.WantedCount() != 4 {
		t.Fatalf("second check: new %v, labels %d, waiting %d", info.New, b.NewCount(), b.WantedCount())
	}
	get(t, a, slug)
	if asked := site.took(); len(asked) != 4 {
		t.Errorf("resuming asked for %v, want the 4 left", asked)
	}
}

// T3: chapters you deleted stay deleted.
func TestCheckLeavesDeletedChaptersAlone(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 60)...), Pick{}, true)
	if n, err := a.Store.DeleteChapters(slug, 1, 50); n != 50 || err != nil {
		t.Fatal(n, err)
	}
	site.took()
	check(t, a, slug, novel(site, names("c", 1, 61)...))
	get(t, a, slug)
	if asked := site.took(); !reflect.DeepEqual(asked, []string{link("c61")}) {
		t.Errorf("asked for %v, want only the new chapter", asked)
	}
	for _, c := range load(t, a, slug).Chapters[:50] {
		if c.State != library.StatePending || c.Wanted {
			t.Fatalf("chapter %d: state %q wanted %v", c.Number, c.State, c.Wanted)
		}
	}
}

// T4: with Keep up to date off, new chapters are listed, not downloaded.
func TestNewChaptersOnlyListedWhenNotKeepingUp(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 400)...), Pick{From: 1, To: 50}, false)
	site.took()
	b, info := check(t, a, slug, novel(site, names("c", 1, 407)...))
	if len(info.New) != 7 || b.NewCount() != 7 || HasWork(b) {
		t.Fatalf("new %v, labels %d, work %v", info.New, b.NewCount(), HasWork(b))
	}
	get(t, a, slug)
	if asked := site.took(); len(asked) != 0 {
		t.Errorf("downloaded %v", asked)
	}
}

// T5: a prologue added before chapter 1 moves every number, and everything
// saved stays with its own chapter.
func TestRenumberingKeepsEverythingWithItsChapter(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 10)...), Pick{}, true)
	st := a.Store
	if err := errors.Join(st.SetReading(slug, 4), st.SetLine(slug, 4, 12, 0.5), st.MarkRead(slug, 1, 3, true),
		st.WriteTranslation(slug, 4, "english of c4")); err != nil {
		t.Fatal(err)
	}
	var told []string
	st.OnRenumber(func(s string) { told = append(told, s) })
	site.took()

	b, info := check(t, a, slug, novel(site, append([]string{"prologue"}, names("c", 1, 10)...)...))
	if len(info.New) != 1 || !info.Renumbered || len(told) != 1 {
		t.Fatalf("info %+v, told %v", info, told)
	}
	get(t, a, slug)
	if asked := site.took(); !reflect.DeepEqual(asked, []string{link("prologue")}) {
		t.Errorf("asked for %v, want only the prologue", asked)
	}
	b = load(t, a, slug)
	if b.Chapters[0].URL != link("prologue") || b.Chapters[4].URL != link("c4") || b.Chapters[4].Number != 5 {
		t.Fatalf("order: %+v", b.Chapters[:5])
	}
	for _, n := range append([]string{"prologue"}, names("c", 1, 10)...) {
		textIs(t, a, b, n)
	}
	r := st.Reading(slug)
	if r.Chapter != 5 || r.Para != 12 || r.Off != 0.5 {
		t.Errorf("place = %+v, want chapter 5 at the same line", r.Place)
	}
	for _, c := range b.Chapters {
		if want := c.Number >= 2 && c.Number <= 4; r.HasRead(c.ID()) != want {
			t.Errorf("chapter %d (%s): read = %v", c.Number, c.URL, !want)
		}
	}
	if got, _ := st.ReadTranslation(slug, 5); got != "english of c4" {
		t.Errorf("translation of chapter 5 = %q", got)
	}
	if got, err := st.ReadTranslation(slug, 4); err == nil {
		t.Errorf("chapter 4 got another chapter's translation: %q", got)
	}

	// A second one in the middle, and one taken down that's saved here.
	list := append([]string{"prologue"}, names("c", 1, 4)...)
	list = append(append(list, "extra"), names("c", 6, 11)...)
	b, _ = check(t, a, slug, novel(site, list...))
	get(t, a, slug)
	b = load(t, a, slug)
	for _, n := range append(append([]string{}, list...), "c5") {
		textIs(t, a, b, n)
	}
	seen := map[int]bool{}
	for i, c := range b.Chapters {
		if c.Number != i+1 || seen[c.ID()] {
			t.Errorf("chapter %d: number %d, id %d used twice: %v", i+1, c.Number, c.ID(), seen[c.ID()])
		}
		seen[c.ID()] = true
		if c.Removed != (c.URL == link("c5")) {
			t.Errorf("chapter %d (%s) removed = %v", c.Number, c.URL, c.Removed)
		}
	}
}

// A site that gives positions instead of links (NovelBin): inserting one
// moves every position, so titles decide.
func TestRenumberingWithoutLinks(t *testing.T) {
	for _, titled := range []bool{true, false} {
		a, _ := newArchiver(t)
		mk := func(names ...string) *source.Novel {
			n := &source.Novel{SiteID: "generic", SiteName: "Stories", URL: siteURL, Title: "Book", TOCMode: "list"}
			for i, name := range names {
				n.Chapters = append(n.Chapters, source.ChapterRef{Number: i + 1, Title: name, Index: i})
			}
			return n
		}
		var list []string
		for i := 1; i <= 8; i++ {
			title := fmt.Sprintf("Chapter %d", i)
			if titled {
				title += ": Part " + string(rune('A'+i))
			}
			list = append(list, title)
		}
		b, _, err := a.Merge("", mk(list...), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range b.Chapters {
			if err := a.Store.WriteChapter(b.Slug, c.Number, "text of "+c.Title); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := a.Store.Update(b.Slug, func(b *library.Book) error {
			for i := range b.Chapters {
				b.Chapters[i].State = library.StateOK
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		b, info, err := a.Merge(b.Slug, mk(append([]string{"Prologue"}, list...)...), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(info.New) != 1 || len(b.Chapters) != 9 {
			t.Fatalf("titled=%v: new %v of %d chapters", titled, info.New, len(b.Chapters))
		}
		for _, c := range b.Chapters[1:] {
			if got, _ := a.Store.ReadChapter(b.Slug, c.Number); got != "text of "+c.Title || c.State != library.StateOK {
				t.Errorf("titled=%v: chapter %d %q (%q) holds %q", titled, c.Number, c.Title, c.State, got)
			}
		}
	}
}

// T6: an empty list, one that's far too short, or no list at all changes
// nothing. A short list that stays the same for a day is believed.
func TestBadListsChangeNothing(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 40)...), Pick{From: 1, To: 20}, true)
	before := load(t, a, slug)

	empty := novel(site)
	noList := &source.Novel{SiteID: "generic", SiteName: "Stories", URL: siteURL, Title: "Stories home", TOCMode: "crawl", FirstChapterURL: link("c1")}
	short := novel(site, names("c", 1, 10)...)
	short.Title = "Another title"
	other := novel(site, names("other", 1, 40)...)
	for what, n := range map[string]*source.Novel{"empty": empty, "unreadable": noList, "short": short, "other links": other} {
		_, _, err := a.Merge(slug, n, AfterCheck)
		var le *ListError
		if !errors.As(err, &le) || le.Links != (what == "other links") {
			t.Errorf("%s list: err = %v", what, err)
		}
		after := load(t, a, slug)
		if !reflect.DeepEqual(after.Chapters, before.Chapters) || after.Title != before.Title || after.TOCMode != before.TOCMode {
			t.Errorf("%s list changed the book", what)
		}
	}

	// Really gone: the same short list a day later. Saved ones stay.
	if _, _, err := a.Merge(slug, short, AfterCheck); !IsListError(err) {
		t.Fatal("the same list again must still be refused on the same day")
	}
	if _, err := a.Store.Update(slug, func(b *library.Book) error {
		b.Short.Seen = b.Short.Seen.Add(-25 * time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b, _ := check(t, a, slug, short)
	if ok, _, _, _ := b.Counts(); ok != 20 || len(b.Chapters) != 20 || !b.Chapters[19].Removed || b.Short != nil {
		t.Errorf("after a day: %d saved of %d, %+v", ok, len(b.Chapters), b.Short)
	}
	// Links that all changed are never believed on their own.
	if _, _, err := a.Merge(slug, other, AfterCheck); !IsListError(err) {
		t.Error("different links must be refused")
	}
	if load(t, a, slug).Short != nil {
		t.Error("...and must not start the one-day wait")
	}
}

// A site that moved to another address, or changed its links but kept the
// chapter titles, is matched for certain.
func TestMovedSiteIsRecognised(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 10)...), Pick{}, true)
	moved := novel(site, names("c", 1, 11)...)
	relinked := novel(site, names("c", 1, 12)...)
	for i := range moved.Chapters {
		moved.Chapters[i].URL = strings.Replace(moved.Chapters[i].URL, "stories.test", "stories2.test", 1)
	}
	for i := range relinked.Chapters {
		relinked.Chapters[i].URL = fmt.Sprintf("https://stories2.test/read/%d", 900+i)
	}
	if _, info := check(t, a, slug, moved); len(info.New) != 1 {
		t.Errorf("moved: new = %v", info.New)
	}
	if b, info := check(t, a, slug, relinked); len(info.New) != 1 || b.Chapters[0].State != library.StateOK {
		t.Errorf("relinked: new = %v, chapter 1 %q", info.New, b.Chapters[0].State)
	}
}

// T7: a book on a site with no chapter list resumes where it stopped, and
// once it has reached the end, a check finds a chapter added later.
func TestFollowingLinksResumesAndFindsNewChapters(t *testing.T) {
	a, site := newArchiver(t)
	for i := 1; i <= 6; i++ {
		p := testPage{text: textOfChapter(fmt.Sprintf("c%d", i)), next: link(fmt.Sprintf("c%d", i+1))}
		if i == 6 {
			p.next = siteURL // the end links back to the novel's page
		}
		site.set(link(fmt.Sprintf("c%d", i)), p)
	}
	n := &source.Novel{SiteID: "generic", SiteName: "Stories", URL: siteURL, Title: "Book", TOCMode: "crawl",
		FirstChapterURL: link("c1"), Vars: map[string]string{"id": "1"}}
	b, _, err := a.Merge("", n, func(b *library.Book, _ *MergeInfo) { Want(b, Pick{}); b.KeepUp = true })
	if err != nil {
		t.Fatal(err)
	}
	slug := b.Slug
	ctx, cancel := context.WithCancel(context.Background())
	saved := 0
	_ = a.Download(ctx, slug, Options{SkipImages: true}, func(ev string, _ any) {
		if ev == "chapter" {
			if saved++; saved == 3 {
				cancel()
			}
		}
	})
	if b = load(t, a, slug); len(b.Chapters) != 3 || b.NextURL != link("c4") || !HasWork(b) {
		t.Fatalf("paused with %d chapters, next %q, work %v", len(b.Chapters), b.NextURL, HasWork(b))
	}

	// The site's page is read again (this used to lose the link).
	if _, _, err := a.Merge(slug, n, AfterCheck); err != nil {
		t.Fatal(err)
	}
	site.took()
	get(t, a, slug)
	if asked := site.took(); !reflect.DeepEqual(asked, []string{link("c4"), link("c5"), link("c6")}) {
		t.Errorf("resuming asked for %v", asked)
	}
	if b = load(t, a, slug); len(b.Chapters) != 6 || b.NextURL != "" || HasWork(b) || b.NewCount() != 0 {
		t.Fatalf("finished with %d chapters, next %q, work %v, new %d", len(b.Chapters), b.NextURL, HasWork(b), b.NewCount())
	}

	// Nothing new: only the last chapter is opened.
	site.took()
	if got, err := a.CheckNext(context.Background(), slug); err != nil || got.More {
		t.Fatalf("check = %+v, %v", got, err)
	}
	if asked := site.took(); !reflect.DeepEqual(asked, []string{link("c6")}) {
		t.Errorf("checking opened %v, want just the last chapter", asked)
	}
	// "Next" that leads to a page that isn't there yet is still the end.
	site.set(link("c6"), testPage{text: textOfChapter("c6"), next: link("c7")})
	if got, err := a.CheckNext(context.Background(), slug); err != nil || got.More {
		t.Fatalf("check with a dead link = %+v, %v", got, err)
	}

	// Chapter 7 comes out, even though chapter 6's text was deleted here.
	site.set(link("c7"), testPage{text: textOfChapter("c7")})
	if _, err := a.Store.DeleteChapters(slug, 6, 6); err != nil {
		t.Fatal(err)
	}
	got, err := a.CheckNext(context.Background(), slug)
	if err != nil || !got.More || got.Locked {
		t.Fatalf("check = %+v, %v", got, err)
	}
	if _, err := a.Store.Update(slug, func(b *library.Book) error { return KeepFollowing(b, got) }); err != nil {
		t.Fatal(err)
	}
	get(t, a, slug)
	b = load(t, a, slug)
	if len(b.Chapters) != 7 || b.Chapters[6].State != library.StateOK || !b.Chapters[6].New || b.Chapters[5].State != library.StatePending {
		t.Fatalf("after chapter 7: %+v", b.Chapters[5:])
	}
	if HasWork(b) {
		t.Error("nothing should be left to do")
	}
}

// T8: a paid chapter that becomes free is downloaded when keeping up, and
// otherwise becomes not saved.
func TestPaidChapterBecomesFree(t *testing.T) {
	for _, keepUp := range []bool{true, false} {
		a, site := newArchiver(t)
		slug := add(t, a, novel(site, "c1", "c2", "$c3", "$c4"), Pick{}, keepUp)
		if c := load(t, a, slug).Chapters[2]; c.State != library.StateLocked || c.Wanted {
			t.Fatalf("c3 = %+v", c)
		}
		b, info := check(t, a, slug, novel(site, "c1", "c2", "c3", "$c4"))
		if len(info.Freed) != 1 || b.Chapters[2].Wanted != keepUp || b.Chapters[3].State != library.StateLocked {
			t.Fatalf("keepUp=%v: freed %v, c3 %+v", keepUp, info.Freed, b.Chapters[2])
		}
		get(t, a, slug)
		want := library.StatePending
		if keepUp {
			want = library.StateOK
		}
		if got := load(t, a, slug).Chapters[2].State; got != want {
			t.Errorf("keepUp=%v: c3 is %q, want %q", keepUp, got, want)
		}
		// A saved chapter that becomes paid stays saved.
		if b, _ := check(t, a, slug, novel(site, "$c1", "c2", "c3", "$c4")); b.Chapters[0].State != library.StateOK {
			t.Errorf("a saved chapter was lost when it became paid: %q", b.Chapters[0].State)
		}
	}
}

// T9: the check for edits, and downloading again, never replace a chapter
// with an incomplete one.
func TestEditsNeverReplaceGoodTextWithBad(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 6)...), Pick{}, true)
	site.set(link("c2"), testPage{text: textOfChapter("c2") + "And one more line the author added."})
	site.set(link("c3"), testPage{text: "Please log in to keep reading this chapter on our site today."})
	site.set(link("c4"), testPage{}) // no text
	site.set(link("c5"), testPage{err: &fetch.HTTPError{Status: 500}})
	var res EditsResult
	steps := 0
	if err := a.CheckEdits(context.Background(), slug, 0, &res, Options{SkipImages: true}, func(string, any) {}, func() { steps++ }); err != nil {
		t.Fatal(err)
	}
	want := EditsResult{Edited: []int{2}, Kept: []int{3, 4}, Unread: []int{5}, Same: []int{1, 6}}
	if !reflect.DeepEqual(res, want) || steps != 6 {
		t.Errorf("result %+v after %d steps, want %+v", res, steps, want)
	}
	b := load(t, a, slug)
	for _, n := range names("c", 1, 6) {
		textIs(t, a, b, n)
	}
	if b.Chapters[1].Revised == "" || b.Chapters[2].Revised != "" {
		t.Errorf("Edited labels: %+v", b.Chapters[1:3])
	}
	if got, _ := a.Store.ReadChapter(slug, 2); !strings.Contains(got, "one more line") {
		t.Error("the edit wasn't saved")
	}

	// It carries on from where it stopped.
	site.took()
	part := EditsResult{Same: []int{1, 2, 3, 4, 5}}
	if err := a.CheckEdits(context.Background(), slug, 0, &part, Options{SkipImages: true}, func(string, any) {}, nil); err != nil {
		t.Fatal(err)
	}
	if asked := site.took(); !reflect.DeepEqual(asked, []string{link("c6")}) || part.Done() != 6 {
		t.Errorf("resumed check asked for %v, done %d", asked, part.Done())
	}

	// "Download everything again" follows the same rule.
	if _, err := a.Store.Update(slug, func(b *library.Book) error { Want(b, Pick{Redo: true}); return nil }); err != nil {
		t.Fatal(err)
	}
	get(t, a, slug)
	b = load(t, a, slug)
	if ok, failed, _, _ := b.Counts(); ok != 6 || failed != 0 || HasWork(b) {
		t.Errorf("after downloading again: %d saved, %d failed", ok, failed)
	}
	for _, n := range names("c", 1, 6) {
		textIs(t, a, b, n)
	}
}

// A problem that isn't about one chapter stops the download and leaves the
// rest waiting, instead of marking every chapter failed.
func TestProblemsLeaveChaptersWaiting(t *testing.T) {
	online := true
	for what, tc := range map[string]struct {
		err  error
		want func(error) bool
	}{
		"check":   {&fetch.CheckError{URL: siteURL}, func(err error) bool { var c *fetch.CheckError; return errors.As(err, &c) }},
		"blocked": {fmt.Errorf("%w: x", fetch.ErrBlocked), func(err error) bool { return errors.Is(err, fetch.ErrBlocked) }},
		"offline": {&net.DNSError{Err: "no such host"}, func(err error) bool { return errors.Is(err, fetch.ErrOffline) }},
	} {
		a, site := newArchiver(t)
		a.Online = func() bool { return online }
		online = what != "offline"
		b, _, err := a.Merge("", novel(site, names("c", 1, 8)...), func(b *library.Book, _ *MergeInfo) { Want(b, Pick{}) })
		if err != nil {
			t.Fatal(err)
		}
		for i := 3; i <= 8; i++ {
			site.set(link(fmt.Sprintf("c%d", i)), testPage{err: tc.err})
		}
		err = a.Download(context.Background(), b.Slug, Options{SkipImages: true, Concurrency: 1}, func(string, any) {})
		if !tc.want(err) {
			t.Errorf("%s: err = %v", what, err)
		}
		b = load(t, a, b.Slug)
		if ok, failed, _, _ := b.Counts(); ok != 2 || failed != 0 || b.WantedCount() != 6 {
			t.Errorf("%s: saved %d, failed %d, waiting %d; want 2 0 6", what, ok, failed, b.WantedCount())
		}
	}

	// The site being down while the internet works is the chapter's problem.
	a, site := newArchiver(t)
	a.Online = func() bool { return true }
	n := novel(site, "c1", "c2")
	site.set(link("c1"), testPage{err: &net.DNSError{Err: "no such host"}})
	slug := add(t, a, n, Pick{}, true)
	b := load(t, a, slug)
	if b.Chapters[0].State != library.StateFailed || b.Chapters[1].State != library.StateOK {
		t.Errorf("states %q %q", b.Chapters[0].State, b.Chapters[1].State)
	}
	// A check tries it again, once.
	site.set(link("c1"), testPage{text: textOfChapter("c1")})
	check(t, a, slug, n)
	get(t, a, slug)
	if got := load(t, a, slug).Chapters[0].State; got != library.StateOK {
		t.Errorf("a failed chapter wasn't tried again by the check: %q", got)
	}
}

// Chapters changed by something else while a download runs are respected:
// one asked for joins it, and one cancelled isn't downloaded.
func TestDownloadFollowsChangesWhileItRuns(t *testing.T) {
	a, site := newArchiver(t)
	b, _, err := a.Merge("", novel(site, names("c", 1, 10)...), func(b *library.Book, _ *MergeInfo) { Want(b, Pick{From: 1, To: 4}) })
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	site.before = func(string) {
		once.Do(func() {
			if _, err := a.Store.Update(b.Slug, func(b *library.Book) error {
				b.ByNumber(9).Wanted = true
				b.ByNumber(3).Wanted = false
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	if err := a.Download(context.Background(), b.Slug, Options{SkipImages: true, Concurrency: 1}, func(string, any) {}); err != nil {
		t.Fatal(err)
	}
	if got, want := site.took(), []string{link("c1"), link("c2"), link("c4"), link("c9")}; !reflect.DeepEqual(got, want) {
		t.Errorf("asked for %v, want %v", got, want)
	}
}

// Opening a chapter saves just that one, and when a download already has it
// in hand, waits for that instead of fetching it twice.
func TestOpeningOneChapter(t *testing.T) {
	a, site := newArchiver(t)
	b, _, err := a.Merge("", novel(site, names("c", 1, 4)...), func(b *library.Book, _ *MergeInfo) { Want(b, Pick{}) })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	none := func(string, any) {}
	if err := a.DownloadChapter(ctx, b.Slug, 3, Options{SkipImages: true}, none); err != nil {
		t.Fatal(err)
	}
	if got := site.took(); !reflect.DeepEqual(got, []string{link("c3")}) {
		t.Errorf("opening chapter 3 asked for %v", got)
	}

	inHand, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	site.before = func(u string) {
		if u == link("c1") {
			once.Do(func() { close(inHand); <-goOn })
		}
	}
	dl := make(chan error, 1)
	go func() { dl <- a.Download(ctx, b.Slug, Options{SkipImages: true, Concurrency: 1}, none) }()
	<-inHand
	open := make(chan error, 1)
	go func() { open <- a.DownloadChapter(ctx, b.Slug, 1, Options{SkipImages: true}, none) }()
	select {
	case <-open:
		t.Error("it should wait for the download that has the chapter")
	case <-time.After(50 * time.Millisecond):
	}
	close(goOn)
	if err := errors.Join(<-dl, <-open); err != nil {
		t.Fatal(err)
	}
	if got := site.took(); len(got) != 3 {
		t.Errorf("asked for %v, want chapters 1, 2 and 4 once each", got)
	}
}

func TestSplitTitle(t *testing.T) {
	for title, want := range map[string]struct {
		n int
		w string
	}{
		"Chapter 12: The Fall":           {12, "thefall"},
		"Chapter 702: Chapter 702 Dawn":  {702, "dawn"},
		"Vol. 2 Chapter 5 - It's Over":   {5, "itsover"},
		"12. The Fall":                   {12, "thefall"},
		"第12章 开始":                        {12, "开始"},
		"Chapter 9":                      {9, ""},
		"100 Years Later":                {0, "100yearslater"},
		"Chapter 7: 100 Years":           {7, "100years"},
		"Prologue":                       {0, "prologue"},
		"Chapter 429: The Girl With [6]": {429, "thegirlwith6"},
	} {
		if n, w := splitTitle(title); n != want.n || w != want.w {
			t.Errorf("splitTitle(%q) = %d, %q; want %d, %q", title, n, w, want.n, want.w)
		}
	}
}
