package reader

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"novelarchiver/internal/library"
)

func setup(t *testing.T) *library.Store {
	store, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &library.Book{Slug: "test-novel", Title: "Test Novel", Author: "A", SiteName: "Site", TOCMode: "list"}
	for i := 1; i <= 3; i++ {
		b.Chapters = append(b.Chapters, library.Chapter{Number: i, Title: "Ch " + string(rune('0'+i)), State: library.StateOK})
		if err := store.WriteChapter(b.Slug, i, `<h1 class="ch-title">Ch</h1><p class="sys">[Status]</p><p>Body `+string(rune('0'+i))+`</p>`); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Save(b); err != nil {
		t.Fatal(err)
	}
	return store
}

func get(h *Handler, path string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Code, rec.Body.String()
}

func TestReaderPages(t *testing.T) {
	store := setup(t)
	h := &Handler{Store: store}

	code, body := get(h, "/library/test-novel/")
	if code != 200 || !strings.Contains(body, "Test Novel") || !strings.Contains(body, `href="2"`) {
		t.Fatalf("toc: %d %.300s", code, body)
	}
	code, body = get(h, "/library/test-novel/2")
	if code != 200 || !strings.Contains(body, `<p class="sys">[Status]</p>`) || !strings.Contains(body, `href="1" rel="prev"`) || !strings.Contains(body, `href="3" rel="next"`) {
		t.Fatalf("chapter: %d %.500s", code, body)
	}
	if strings.Contains(body, "fonts.googleapis") {
		t.Errorf("reader must not load web fonts")
	}
	if code, _ := get(h, "/library/../secret/"); code != 404 {
		t.Errorf("path escape not rejected: %d", code)
	}
	if code, _ := get(h, "/library/test-novel/img/../../x"); code == 200 {
		t.Errorf("image path escape served")
	}
}

func TestDeleteChapterRange(t *testing.T) {
	store := setup(t)
	n, err := store.DeleteChapters("test-novel", 1, 2)
	if err != nil || n != 2 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	b, _ := store.Load("test-novel")
	ok, _, _, pending := b.Counts()
	if ok != 1 || pending != 2 {
		t.Errorf("ok=%d pending=%d", ok, pending)
	}
	code, body := get(&Handler{Store: store}, "/library/test-novel/1")
	if code != 200 || !strings.Contains(body, "isn't downloaded") {
		t.Errorf("deleted chapter page: %d", code)
	}
	if _, err := store.DeleteChapters("test-novel", 5, 2); err == nil {
		t.Errorf("reversed range accepted")
	}
}

func TestUntranslatedChapterTranslatesWhenOpened(t *testing.T) {
	store := setup(t)
	b, _ := store.Load("test-novel")
	b.Language = "zh"
	if err := store.Save(b); err != nil {
		t.Fatal(err)
	}
	calls := 0
	var paused time.Duration
	h := &Handler{Store: store, Paused: func() time.Duration { return paused },
		Translate: func(_ context.Context, slug string, n int) error {
			calls++
			return store.WriteTranslation(slug, n, "<p>English</p>")
		}}

	_, body := get(h, "/library/test-novel/1")
	if !strings.Contains(body, "Translating this chapter") || !strings.Contains(body, "?translate=auto") || calls != 0 {
		t.Fatalf("first look should show the original and reload to translate (calls %d): %.300s", calls, body)
	}
	_, body = get(h, "/library/test-novel/1?translate=auto")
	if calls != 1 || !strings.Contains(body, "English") || strings.Contains(body, "location.replace('?translate=auto')") {
		t.Fatalf("the reload should translate once and not ask again (calls %d)", calls)
	}

	// While Google asks for a break: no reload, a note saying when.
	paused = 12 * time.Minute
	_, body = get(h, "/library/test-novel/2")
	if strings.Contains(body, "location.replace('?translate=auto')") || !strings.Contains(body, "about 12 min") || calls != 1 {
		t.Fatalf("paused: should wait, not translate (calls %d)", calls)
	}
}

// The reader opens at the line it was left at, and records places and read
// marks. A late or bad one changes nothing.
func TestPlaceAndReadMarks(t *testing.T) {
	st, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &library.Book{Slug: "demo", Title: "Demo", Schema: library.Schema}
	for i := 1; i <= 9; i++ {
		b.Chapters = append(b.Chapters, library.Chapter{Number: i, Title: "Chapter", URL: "u", State: library.StateOK})
		if i == 9 {
			continue // not saved
		}
		if err := st.WriteChapter("demo", i, "<p>text</p>"); err != nil {
			t.Fatal(err)
		}
	}
	b.Chapters[8].State = library.StatePending
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	h := &Handler{Store: st}
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code, rec.Body.String()
	}
	get("/library/demo/2")
	if code, _ := get("/library/demo/place?ch=2&para=14&off=0.375"); code != 204 {
		t.Fatalf("place: %d", code)
	}
	if _, page := get("/library/demo/2"); !strings.Contains(page, `data-para="14" data-off="0.375"`) {
		t.Error("the page doesn't know where it was left")
	}
	if r := st.Reading("demo"); len(r.Read) != 0 {
		t.Errorf("opening a chapter marked it read: %v", r.Read)
	}
	if code, _ := get("/library/demo/read?ch=2"); code != 204 || !st.Reading("demo").HasRead(2) {
		t.Errorf("read: %d, %v", code, st.Reading("demo").Read)
	}

	get("/library/demo/7") // a jump
	get("/library/demo/place?ch=2&para=99&off=0")
	if r := st.Reading("demo"); r.Chapter != 7 || r.Para != 0 || r.Back == nil || r.Back.Para != 14 || len(r.Read) != 1 {
		t.Errorf("after a jump and a late save: %+v, back %+v", r, r.Back)
	}
	for _, bad := range []string{"place?ch=7&para=-1&off=0", "place?ch=7&para=1&off=2", "place?ch=7&para=1&off=NaN", "place?ch=x", "read?ch=77", "read"} {
		if code, _ := get("/library/demo/" + bad); code != 400 {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	if r := st.Reading("demo"); r.Chapter != 7 || r.Para != 0 {
		t.Errorf("a bad request moved the place: %+v", r)
	}
	if _, page := get("/library/demo/9"); strings.Contains(page, "data-para=") || st.Reading("demo").Chapter != 7 {
		t.Error("a chapter that isn't saved mustn't move the place")
	}
}
