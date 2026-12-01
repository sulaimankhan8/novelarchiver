package archiver

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

// otherSite is the same novel somewhere else: other links, and numbers one
// higher because it counts the prologue.
func otherSite(site *testSite, from, to int) *source.Novel {
	n := &source.Novel{SiteID: "other", SiteName: "Other Site", URL: "https://other.test/book", Title: "Book", TOCMode: "list"}
	add := func(title, name string) {
		u := "https://other.test/read/" + name
		n.Chapters = append(n.Chapters, source.ChapterRef{Number: len(n.Chapters) + 1, Title: title, URL: u, Index: len(n.Chapters)})
		site.set(u, testPage{text: textOfChapter("other " + name)})
	}
	add("Prologue", "prologue")
	for i := from; i <= to; i++ {
		title := fmt.Sprintf("Chapter %d - %s", i+1, strings.ToUpper(fmt.Sprintf("c%d", i)))
		if i%5 == 0 {
			title = fmt.Sprintf("Chapter %d", i+1) // this site left some titles out
		}
		add(title, fmt.Sprintf("c%d", i))
	}
	return n
}

// T13: changing to a site that numbers chapters differently, and back,
// loses nothing.
func TestChangeSiteAndBack(t *testing.T) {
	a, site := newArchiver(t)
	st := a.Store
	slug := add(t, a, novel(site, names("c", 1, 30)...), Pick{From: 1, To: 20}, true)
	// Chapter 8 is saved here, but the other site doesn't have it.
	other := otherSite(site, 1, 33)
	for i, r := range other.Chapters {
		if strings.HasSuffix(r.URL, "/c8") {
			other.Chapters = append(other.Chapters[:i:i], other.Chapters[i+1:]...)
			break
		}
	}
	for i := range other.Chapters {
		other.Chapters[i].Number, other.Chapters[i].Index = i+1, i
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SetReading(slug, 10))
	must(st.SetLine(slug, 10, 7, 0.5))
	must(st.MarkRead(slug, 1, 9, true))
	must(st.MarkRead(slug, 25, 25, true)) // read on paper, say: it isn't saved
	before := load(t, a, slug)
	ids := []int{st.Reading(slug).File}

	m, al := PlanMove(before, other, ids)
	if m.Refused != "" || al == nil {
		t.Fatalf("refused: %s", m.Refused)
	}
	want := Move{Site: "Other Site", Chapters: 33, Known: 30, Matched: 29, Extra: 4, Missing: 1, Place: 10, PlaceThere: 10}
	if m != want {
		t.Errorf("plan = %+v\nwant   %+v", m, want)
	}
	if !reflect.DeepEqual(load(t, a, slug), before) {
		t.Error("planning changed the book")
	}

	site.took()
	b, err := st.Update(slug, func(b *library.Book) error { _, err := ApplyMove(b, other, ids); return err })
	must(err)
	if ok, _, _, _ := b.Counts(); ok != 20 || HasWork(b) || b.NewCount() != 0 || !b.KeepUp || b.SiteName != "Other Site" {
		t.Errorf("after: %d saved, work %v, new %d, keepUp %v, site %s", ok, HasWork(b), b.NewCount(), b.KeepUp, b.SiteName)
	}
	holds := func(b *library.Book) {
		t.Helper()
		// Every saved chapter still holds its own text, and its read mark.
		for _, c := range b.Chapters {
			if c.State != library.StateOK {
				continue
			}
			old := before.ByID(c.ID())
			got, _ := st.ReadChapter(slug, c.Number)
			name := strings.TrimPrefix(old.URL, siteURL+"/")
			if !strings.Contains(got, "told in "+name+",") {
				t.Errorf("chapter %d (%s) holds %.60q, want the text of %s", c.Number, c.Title, got, name)
			}
		}
		r := st.Reading(slug)
		if at := b.ByNumber(r.Chapter); at == nil || before.ByID(at.ID()).URL != link("c10") || r.Para != 7 || r.Off != 0.5 {
			t.Errorf("place = %+v, want c10 at the same line", r.Place)
		}
		for i := 1; i <= 9; i++ {
			if !r.HasRead(i) {
				t.Errorf("c%d lost its read mark", i)
			}
		}
	}
	holds(b)
	if c8 := b.ByID(8); c8 == nil || !c8.Removed || c8.State != library.StateOK {
		t.Errorf("chapter 8 is only here, so it's kept: %+v", c8)
	}

	// A check now reads the new site, and only gets what's new there.
	more := *other
	more.Chapters = append(append([]source.ChapterRef{}, other.Chapters...),
		source.ChapterRef{Number: 34, Title: "Chapter 35 - C34", URL: "https://other.test/read/c34", Index: 33})
	site.set("https://other.test/read/c34", testPage{text: textOfChapter("other c34")})
	_, info := check(t, a, slug, &more)
	get(t, a, slug)
	if asked := site.took(); len(info.New) != 1 || !reflect.DeepEqual(asked, []string{"https://other.test/read/c34"}) {
		t.Errorf("check found %v and asked for %v", info.New, asked)
	}

	// Back again: the chapter saved since is kept.
	b, err = st.Update(slug, func(b *library.Book) error { _, err := UndoMove(b); return err })
	must(err)
	if ok, _, _, _ := b.Counts(); ok != 21 || b.URL != siteURL || b.SiteID != "generic" || b.Previous != nil || HasWork(b) {
		t.Errorf("back: %d saved, %s, %s", ok, b.URL, b.SiteID)
	}
	extra := 0
	for _, c := range b.Chapters {
		switch {
		case c.Removed:
			extra++
			if got, _ := st.ReadChapter(slug, c.Number); !strings.Contains(got, "other c34") {
				t.Errorf("kept chapter holds %.60q", got)
			}
		case before.ByID(c.ID()) == nil || before.ByID(c.ID()).URL != c.URL:
			t.Errorf("chapter %d (%s) came back as another chapter", c.Number, c.URL)
		}
	}
	if extra != 1 || len(b.Chapters) != 31 {
		t.Errorf("%d kept of %d chapters", extra, len(b.Chapters))
	}
	for i := 1; i <= 20; i++ {
		textIs(t, a, b, fmt.Sprintf("c%d", i))
	}
	if r := st.Reading(slug); r.Chapter != 10 || r.Para != 7 || !r.HasRead(25) || !r.HasRead(9) {
		t.Errorf("back: place %+v, read %v", r.Place, r.Read)
	}
	if _, err := st.Update(slug, func(b *library.Book) error { _, err := UndoMove(b); return err }); err == nil {
		t.Error("there's nothing to go back to now")
	}
	if _, info := check(t, a, slug, novel(site, names("c", 1, 30)...)); len(info.New) != 0 {
		t.Errorf("the old site should have nothing new: %v", info.New)
	}
}

func TestChangeSiteRefusesWhenUnsure(t *testing.T) {
	a, site := newArchiver(t)
	slug := add(t, a, novel(site, names("c", 1, 30)...), Pick{From: 1, To: 5}, true)
	b := load(t, a, slug)
	good := otherSite(site, 1, 30)

	numbersOnly := otherSite(site, 1, 30)
	for i := range numbersOnly.Chapters {
		numbersOnly.Chapters[i].Title = fmt.Sprintf("Chapter %d", i+1)
	}
	noPlace := otherSite(site, 12, 30) // the chapter being read isn't there
	foreign := otherSite(site, 1, 30)
	foreign.Language = "zh"
	noList := otherSite(site, 1, 30)
	noList.TOCMode, noList.Chapters = "crawl", nil
	different := otherSite(site, 1, 30)
	for i := range different.Chapters {
		different.Chapters[i].Title = fmt.Sprintf("Chapter %d: Another tale %d", i, i)
	}
	different.Chapters[3].Title = "Chapter 3: c3"
	different.Chapters[10].Title = "Chapter 10: c10"

	if m, _ := PlanMove(b, good, []int{10}); m.Refused != "" {
		t.Errorf("a good match was refused: %s", m.Refused)
	}
	for what, n := range map[string]*source.Novel{"numbers only": numbersOnly, "place missing": noPlace, "another language": foreign,
		"no list": noList, "another book": different, "the same site": novel(site, names("c", 1, 30)...)} {
		if m, al := PlanMove(b, n, []int{10}); m.Refused == "" || al != nil {
			t.Errorf("%s: should be refused, got %+v", what, m)
		}
		if _, err := a.Store.Update(slug, func(b *library.Book) error { _, err := ApplyMove(b, n, []int{10}); return err }); err == nil {
			t.Errorf("%s: was applied", what)
		}
	}
	if got := load(t, a, slug); got.SiteName != b.SiteName || !reflect.DeepEqual(got.Chapters, b.Chapters) {
		t.Error("a refused change altered the book")
	}
}
