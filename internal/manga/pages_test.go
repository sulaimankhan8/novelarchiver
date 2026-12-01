package manga

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestInPlace(t *testing.T) {
	for _, c := range []struct {
		files []string
		want  int
		out   []string
	}{
		{[]string{"001.jpg", "002.jpg"}, 2, []string{"001.jpg", "002.jpg"}},
		{[]string{"001.jpg", "003.png"}, 3, []string{"001.jpg", "", "003.png"}},
		{[]string{"002.jpg"}, 4, []string{"", "002.jpg", "", ""}},
		{[]string{"001.jpg", "003.jpg"}, 0, []string{"001.jpg", "", "003.jpg"}}, // saved before pages were counted
		{[]string{"a.jpg", "b.jpg"}, 3, []string{"a.jpg", "b.jpg"}},
		{nil, 3, nil},
	} {
		if got := inPlace(c.files, c.want); !reflect.DeepEqual(got, c.out) {
			t.Errorf("inPlace(%v, %d) = %v, want %v", c.files, c.want, got, c.out)
		}
	}
}

// saveComic saves a series of two chapters, with three pages each.
func saveComic(t *testing.T) (*Service, *comicSite, string, int) {
	t.Helper()
	s, site := newComics(t)
	site.set(func() { site.list = chapters(1, 2) })
	slug, err := s.AddByURL(site.srv.URL+"/comic/1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	idle(t, s)
	site.took()
	return s, site, slug, series(t, s, slug).Chapters[0].Key
}

func TestMissingPageKeepsItsPlace(t *testing.T) {
	s, site, slug, key := saveComic(t)
	dir := s.store.ChapterDir(slug, key)
	if err := os.Remove(filepath.Join(dir, "002.png")); err != nil {
		t.Fatal(err)
	}
	v, err := s.Chapter(slug, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Pages) != 3 || len(v.Dims) != 3 || v.Pages[1] != "" || !strings.HasSuffix(v.Pages[2], "/003.png") {
		t.Fatalf("pages %v, sizes %v", v.Pages, v.Dims)
	}

	before, err := os.ReadFile(filepath.Join(dir, "003.png"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.DownloadPage(slug, key, 2, false)
	if err != nil || r.Status != "saved" {
		t.Fatalf("%+v, %v", r, err)
	}
	if got := site.took(); !reflect.DeepEqual(got, []string{"c1"}) {
		t.Errorf("asked for %v", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "002.png"))
	if err != nil || !strings.Contains(string(data), "/img/c1/1.png") {
		t.Errorf("page 2 is %.60q, %v", data, err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "003.png")); string(after) != string(before) {
		t.Error("page 3 changed")
	}
	c := series(t, s, slug).ByKey(key)
	if c.State != StateOK || c.Pages != 3 || c.Bytes < 3*int64(len(png)) {
		t.Errorf("the chapter is %+v", c)
	}
}

// A damaged page of another type is replaced, not kept beside the new one.
func TestDownloadPageReplacesAnotherType(t *testing.T) {
	s, _, slug, key := saveComic(t)
	dir := s.store.ChapterDir(slug, key)
	if err := os.Rename(filepath.Join(dir, "003.png"), filepath.Join(dir, "003.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DownloadPage(slug, key, 3, false); err != nil {
		t.Fatal(err)
	}
	files, _ := s.store.PageFiles(slug, key)
	if !reflect.DeepEqual(files, []string{"001.png", "002.png", "003.png"}) {
		t.Errorf("the files are %v", files)
	}
}

// If the site's chapter has changed, page 2 may not be the same page.
func TestDownloadPageRefusesAChangedChapter(t *testing.T) {
	s, site, slug, key := saveComic(t)
	path := filepath.Join(s.store.ChapterDir(slug, key), "002.png")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	site.set(func() { site.pages["c1"] = 4 })
	if _, err := s.DownloadPage(slug, key, 2, false); err == nil || !strings.Contains(err.Error(), "4 pages") {
		t.Errorf("it said %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the saved page changed")
	}
	for _, n := range []int{0, 4} {
		if _, err := s.DownloadPage(slug, key, n, false); err == nil {
			t.Errorf("there's no page %d, but it was downloaded", n)
		}
	}
}

// Opening the chapter you jumped away from, without Back, returns to its
// page, unless another page of it is asked for.
func TestOpeningTheChapterYouLeft(t *testing.T) {
	s, _ := newComics(t)
	b := &Book{Slug: "x", Title: "X", Schema: Schema}
	for i := 1; i <= 30; i++ {
		b.Chapters = append(b.Chapters, Chapter{Key: 100 + i, Number: i, State: StateFailed})
	}
	if err := s.store.Save(b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{9, 2} {
		for _, p := range []Place{{105, 0}, {105, 9}, {120, 0}} {
			if err := s.SetReading("x", p.Key, p.Page); err != nil {
				t.Fatal(err)
			}
		}
		v, err := s.Chapter("x", 105)
		if err != nil || v.ReadPage != 9 {
			t.Fatalf("it opens at page %d, %v", v.ReadPage, err)
		}
		if v, err := s.Chapter("x", 110); err != nil || v.ReadPage != 0 {
			t.Errorf("another chapter opens at page %d, %v", v.ReadPage, err)
		}
		if err := s.SetReading("x", 105, want); err != nil {
			t.Fatal(err)
		}
		if b := series(t, s, "x"); b.ReadKey != 105 || b.ReadPage != want || b.Back != nil {
			t.Errorf("asked for page %d, and the place is %d, page %d, with %+v to go back to", want, b.ReadKey, b.ReadPage, b.Back)
		}
	}
}

func TestDownloadPageWaitsForWiFi(t *testing.T) {
	s, site, slug, key := saveComic(t)
	s.jobs.MayDownload = func() bool { return false }
	if r, err := s.DownloadPage(slug, key, 1, false); err != nil || r.Status != "mobile" || len(site.took()) != 0 {
		t.Errorf("%+v, %v", r, err)
	}
	if r, err := s.DownloadPage(slug, key, 1, true); err != nil || r.Status != "saved" {
		t.Errorf("%+v, %v", r, err)
	}
}

// A chapter with no pages left becomes failed, so it can be downloaded
// again. The others, the place and the read marks stay as they are.
func TestLostChapterBecomesFailed(t *testing.T) {
	s, _, slug, key := saveComic(t)
	if err := s.SetReading(slug, key, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(slug, []int{key}, true); err != nil {
		t.Fatal(err)
	}
	dir := s.store.ChapterDir(slug, key)

	// While a new copy is being swapped in, it isn't lost.
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Chapter(slug, key); err != nil {
		t.Fatal(err)
	}
	if c := series(t, s, slug).ByKey(key); c.State != StateOK {
		t.Fatalf("it became %+v while being replaced", c)
	}

	if err := os.RemoveAll(dir + ".old"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Chapter(slug, key)
	if err != nil || len(v.Pages) != 0 {
		t.Fatalf("%+v, %v", v, err)
	}
	b := series(t, s, slug)
	c := b.ByKey(key)
	if c.State != StateFailed || c.Error != missingPages || c.Wanted || !c.Read || b.ReadKey != key || b.ReadPage != 1 {
		t.Errorf("the chapter is %+v, and the place %d, page %d", c, b.ReadKey, b.ReadPage)
	}
	if b.Chapters[1].State != StateOK {
		t.Error("the other chapter changed")
	}
	if st, err := s.OpenChapter(slug, key, false); err != nil || st == "saved" {
		t.Fatalf("%q, %v", st, err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && series(t, s, slug).ByKey(key).State != StateOK; {
		time.Sleep(10 * time.Millisecond)
	}
	if v, err := s.Chapter(slug, key); err != nil || len(v.Pages) != 3 || v.ReadPage != 1 || !v.Read {
		t.Errorf("after downloading: %+v, %v", v, err)
	}
}
