package reader

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"novelarchiver/internal/library"
)

func partBook(t *testing.T, change func(b *library.Book)) (*library.Store, func(path string) chapterData) {
	t.Helper()
	st, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &library.Book{Slug: "demo", Title: "Demo", SiteName: "Site", TOCMode: "list", Schema: library.Schema}
	for i := 1; i <= 9; i++ {
		b.Chapters = append(b.Chapters, library.Chapter{Number: i, Title: "Chapter", URL: "https://example.com/c", State: library.StateOK})
		if err := st.WriteChapter("demo", i, "<p>text</p>"); err != nil {
			t.Fatal(err)
		}
	}
	if change != nil {
		change(b)
	}
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	h := &Handler{Store: st}
	return st, func(path string) chapterData {
		t.Helper()
		code, body := get(h, "/library/demo/"+path)
		var d chapterData
		if err := json.Unmarshal([]byte(body), &d); code != 200 || err != nil {
			t.Fatalf("%s: %d %v %.200s", path, code, err, body)
		}
		return d
	}
}

// Looking at a chapter doesn't move your place; opening it does, and
// returns the line you left it at.
func TestPartOpensAtTheLine(t *testing.T) {
	st, part := partBook(t, nil)
	h := &Handler{Store: st}
	if d := part("3?part=read"); !d.Saved || d.HTML != "<p>text</p>" || d.Prev != 2 || d.Next.Number != 4 || d.Total != 9 {
		t.Errorf("chapter 3: %+v", d)
	}
	if r := st.Reading("demo"); r.Chapter != 0 {
		t.Errorf("looking moved the place to %d", r.Chapter)
	}
	part("3?part=read&open=1")
	get(h, "/library/demo/place?ch=3&para=5&off=0.25")
	if d := part("3?part=read&open=1"); d.Place.Para != 5 || d.Place.Off != 0.25 || d.Place.Spoken || d.Back != 0 {
		t.Errorf("place %+v, back %d", d.Place, d.Back)
	}
	// A jump keeps the line, and going back returns to it.
	if d := part("8?part=read&open=1"); d.Back != 3 || d.Place.Para != 0 || d.Read {
		t.Errorf("after a jump: %+v", d)
	}
	part("9?part=read&open=1")
	if ch, err := st.GoBack("demo"); ch != 3 || err != nil {
		t.Fatal(ch, err)
	}
	if d := part("3?part=read&open=1"); d.Back != 0 || d.Place.Para != 5 || d.Place.Off != 0.25 {
		t.Errorf("back at 3: %+v", d)
	}
	if r := st.Reading("demo"); len(r.Read) != 0 {
		t.Errorf("jumping marked %v read", r.Read)
	}
}

// Whichever you did last, reading or listening, is your place.
func TestPartKnowsWhatYouDidLast(t *testing.T) {
	st, part := partBook(t, nil)
	part("3?part=read&open=1")
	if err := errors.Join(st.SetLine("demo", 3, 5, 0.25), st.SetListenPosition("demo", 3, 41)); err != nil {
		t.Fatal(err)
	}
	if d := part("3?part=read&open=1"); !d.Place.Spoken || d.Place.Seg != 41 {
		t.Errorf("listened last: %+v", d.Place)
	}
	if err := st.SetLine("demo", 3, 9, 0); err != nil {
		t.Fatal(err)
	}
	if d := part("3?part=read&open=1"); d.Place.Spoken || d.Place.Para != 9 {
		t.Errorf("read last: %+v", d.Place)
	}
	if err := st.SetListenPosition("demo", 4, 0); err != nil {
		t.Fatal(err)
	}
	if d := part("4?part=read&open=1"); !d.Place.Spoken || d.Back != 0 {
		t.Errorf("listening moved on: %+v", d)
	}
	if d := part("5?part=read&open=1"); d.Place.Spoken || d.Place.Seg != 0 {
		t.Errorf("a new chapter starts at its top: %+v", d.Place)
	}
}

func TestPartAround(t *testing.T) {
	_, part := partBook(t, func(b *library.Book) {
		b.TOCMode = "crawl"
		b.Chapters[0].State = library.StateGone
		b.Chapters[3].State = library.StateGone
		b.Chapters[4].State = library.StateGone
		b.Chapters[6].State, b.Chapters[6].Locked = library.StatePending, true
		b.Chapters[7].State = library.StateLocked
		b.Chapters[8].State, b.Chapters[8].Wanted = library.StatePending, true
	})
	if d := part("2?part=read"); d.Prev != 0 || d.Next.Number != 3 || d.Gap != 0 || !d.NoList {
		t.Errorf("chapter 2: %+v", d)
	}
	if d := part("3?part=read"); d.Next.Number != 6 || d.Gap != 4 || d.Skip != 0 {
		t.Errorf("chapter 3: %+v, next %+v", d, d.Next)
	}
	if d := part("6?part=read"); d.Prev != 3 || d.Next.Number != 7 || d.Next.State != library.StateLocked || d.Skip != 9 {
		t.Errorf("chapter 6: %+v, next %+v", d, d.Next)
	}
	if d := part("8?part=read"); !d.Next.Waiting || d.Next.State != library.StatePending {
		t.Errorf("chapter 8: next %+v", d.Next)
	}
	if d := part("9?part=read"); d.Next != nil || d.Prev != 8 {
		t.Errorf("chapter 9: %+v", d)
	}
}

// A chapter whose file is gone or empty can be downloaded again, and
// doesn't become your place.
func TestPartMissingFile(t *testing.T) {
	st, part := partBook(t, nil)
	part("2?part=read&open=1")
	if err := errors.Join(os.Remove(st.ChapterPath("demo", 3)), os.WriteFile(st.ChapterPath("demo", 4), []byte(" \n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"3", "4"} {
		if d := part(n + "?part=read&open=1"); d.Saved || d.HTML != "" || d.State != library.StateFailed || d.Error != missingFile {
			t.Errorf("chapter %s: %+v", n, d)
		}
	}
	b, _ := st.Load("demo")
	if c := b.ByNumber(3); c.State != library.StateFailed {
		t.Errorf("chapter 3 is still %q", c.State)
	}
	if c := b.ByNumber(5); c.State != library.StateOK {
		t.Errorf("chapter 5 became %q", c.State)
	}
	if r := st.Reading("demo"); r.Chapter != 2 {
		t.Errorf("the place moved to %d", r.Chapter)
	}
	if code, _ := get(&Handler{Store: st}, "/library/demo/77?part=read&open=1"); code != 404 {
		t.Errorf("no such chapter: %d", code)
	}
}

func TestPartTranslation(t *testing.T) {
	st, _ := partBook(t, func(b *library.Book) { b.Language = "ja" })
	var paused time.Duration
	var fail error
	h := &Handler{Store: st, Paused: func() time.Duration { return paused },
		Translate: func(_ context.Context, slug string, n int) error {
			if fail != nil {
				return fail
			}
			return st.WriteTranslation(slug, n, "<p>English</p>")
		}}
	part := func(path string, v any) {
		t.Helper()
		code, body := get(h, "/library/demo/"+path)
		if err := json.Unmarshal([]byte(body), v); code != 200 || err != nil {
			t.Fatalf("%s: %d %v %.200s", path, code, err, body)
		}
	}
	var d chapterData
	part("2?part=read", &d)
	if !d.Foreign || d.English || !d.Translate || d.Lang != "ja" || d.HTML != "<p>text</p>" || d.Listen {
		t.Errorf("not translated yet: %+v", d)
	}
	var res struct {
		OK        bool
		Error     string
		PausedMin int
	}
	fail, paused = errors.New("busy"), 61*time.Second
	part("2?part=translate", &res)
	if res.OK || res.Error != "busy" || res.PausedMin != 2 {
		t.Errorf("a failed try: %+v", res)
	}
	fail = nil
	part("2?part=translate", &res)
	d = chapterData{}
	part("2?part=read", &d)
	if !res.OK || !d.English || d.Translate || d.Lang != "en" || d.HTML != "<p>English</p>" {
		t.Errorf("translated: %+v, %+v", res, d)
	}
	d = chapterData{}
	part("2?part=read&text=original", &d)
	if !d.English || d.Lang != "ja" || d.HTML != "<p>text</p>" {
		t.Errorf("the original: %+v", d)
	}
}
