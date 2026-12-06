package library

import (
	"fmt"
	"os"
	"sync"
	"testing"
)

func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// What a book saved by the version before this one becomes.
func TestMigrateKeepsEverythingAndAsksForNothing(t *testing.T) {
	s := testStore(t)
	old := bookOf("a", 10, 10)
	old.Schema, old.NextID = 0, 0
	old.Chapters[2].State = StatePending // deleted to save space
	old.Chapters[4].State, old.Chapters[4].Error = StateFailed, "HTTP 500"
	old.Vars = map[string]string{"id": "77", "lastNew": "3", "lastNewAt": "2026-11-28T10:00:00Z", "autoTriedAt": "2026-11-29T10:00:00Z"}
	must(t, s.Save(old))
	must(t, os.WriteFile(s.readingPath("a"), []byte(`{"chapter":8,"at":"2026-11-29T20:00:00Z","seg":41}`), 0o644))

	partial := bookOf("b", 400, 50) // a range: not following the latest
	partial.Schema = 0
	must(t, s.Save(partial))
	paid := bookOf("c", 5, 3) // the latest free chapter is saved
	paid.Schema = 0
	paid.Chapters[3].State, paid.Chapters[4].Locked = StateLocked, true
	must(t, s.Save(paid))
	crawl := bookOf("d", 3, 3)
	crawl.Schema, crawl.TOCMode, crawl.Vars = 0, "crawl", map[string]string{"crawlNext": "https://x.test/4"}
	must(t, s.Save(crawl))
	must(t, s.SetReading("c", 5)) // at the last chapter

	for i := 0; i < 2; i++ { // running it again changes nothing
		must(t, s.MigrateAll())
		b, err := s.Load("a")
		must(t, err)
		if b.Schema != Schema || !b.KeepUp || b.NextID != 11 || b.WantedCount() != 0 {
			t.Fatalf("a: schema %d keepUp %v nextID %d waiting %d", b.Schema, b.KeepUp, b.NextID, b.WantedCount())
		}
		if b.Chapters[2].State != StatePending || b.Chapters[4].State != StateFailed || b.Chapters[4].Error != "HTTP 500" {
			t.Errorf("a: chapter states changed: %+v", b.Chapters[2:5])
		}
		if len(b.Vars) != 1 || b.Vars["id"] != "77" || b.AutoTriedAt.IsZero() {
			t.Errorf("a: vars %v, tried %v", b.Vars, b.AutoTriedAt)
		}
		for _, c := range b.Chapters {
			if c.New != (c.Number > 8) { // the last 3, except the one being read
				t.Errorf("a: chapter %d new = %v", c.Number, c.New)
			}
		}
		r := s.Reading("a")
		if r.Chapter != 8 || r.Seg != 41 || r.At.IsZero() || fmt.Sprint(r.Read) != "[1 2 3 4 5 6 7]" {
			t.Errorf("a: reading = %+v", r)
		}
		for slug, want := range map[string]bool{"b": false, "c": true, "d": false} {
			b, err := s.Load(slug)
			must(t, err)
			if b.KeepUp != want || b.WantedCount() != 0 || b.CrawlTo != 0 {
				t.Errorf("%s: keepUp %v, waiting %d, crawlTo %d", slug, b.KeepUp, b.WantedCount(), b.CrawlTo)
			}
		}
		if d, _ := s.Load("d"); d.NextURL != "https://x.test/4" {
			t.Errorf("d: next link %q", d.NextURL)
		}
		if r := s.Reading("c"); !r.HasRead(5) {
			t.Errorf("c: on its last chapter, so it counts as read: %v", r.Read)
		}
	}

	// A mark taken off by the reader isn't put back by the next start.
	must(t, s.MarkRead("a", 2, 2, false), s.MigrateAll())
	if r := s.Reading("a"); r.HasRead(2) {
		t.Error("the mark came back")
	}
}

// C3: jumping to a far chapter keeps the place left, and marks nothing read.
func TestJumpingAheadKeepsYourPlace(t *testing.T) {
	s := testStore(t)
	b := bookOf("a", 450, 450)
	b.Chapters[429].New = true        // 430
	b.Chapters[104].State = StateGone // 105
	must(t, s.Save(b))
	must(t, s.SetReading("a", 103), s.SetLine("a", 103, 17, 0.25))

	must(t, s.SetReading("a", 429))
	r := s.Reading("a")
	if r.Chapter != 429 || r.Para != 0 || r.Back == nil || r.Back.Chapter != 103 || r.Back.Para != 17 || len(r.Read) != 0 {
		t.Fatalf("after the jump: %+v back %+v", r, r.Back)
	}
	// Going on from there, and jumping again, still lead back to 103.
	must(t, s.SetReading("a", 430), s.SetReading("a", 12))
	if r := s.Reading("a"); r.Chapter != 12 || r.Back == nil || r.Back.Chapter != 103 {
		t.Fatalf("after a second jump: %+v back %+v", r, r.Back)
	}
	if b, _ := s.Load("a"); b.NewCount() != 0 {
		t.Error("an opened chapter is no longer New")
	}
	if ch, err := s.GoBack("a"); ch != 103 || err != nil {
		t.Fatal(ch, err)
	}
	if r := s.Reading("a"); r.Chapter != 103 || r.Para != 17 || r.Off != 0.25 || r.Back != nil {
		t.Fatalf("after going back: %+v back %+v", r, r.Back)
	}

	// Next and previous aren't jumps, even across a number the site skips.
	must(t, s.SetReading("a", 104), s.SetReading("a", 106), s.SetReading("a", 104))
	if r := s.Reading("a"); r.Back != nil {
		t.Errorf("next and previous left a place behind: %+v", r.Back)
	}
	// Opening the chapter you left returns to its line.
	must(t, s.SetLine("a", 104, 5, 0), s.SetReading("a", 300), s.SetReading("a", 104))
	if r := s.Reading("a"); r.Para != 5 || r.Back != nil {
		t.Errorf("reopening the chapter left: %+v back %+v", r, r.Back)
	}
	must(t, s.SetReading("a", 300), s.DropBack("a"))
	if r := s.Reading("a"); r.Chapter != 300 || r.Back != nil {
		t.Errorf("after closing it: %+v", r)
	}
	// A late save from a chapter that has been left changes nothing.
	must(t, s.SetLine("a", 104, 99, 0))
	if r := s.Reading("a"); r.Chapter != 300 || r.Para != 0 {
		t.Errorf("a late save moved the place: %+v", r)
	}
	must(t, s.MarkRead("a", 1, 3, true), s.MarkRead("a", 2, 2, false))
	if r := s.Reading("a"); fmt.Sprint(r.Read) != "[1 3]" {
		t.Errorf("read = %v", r.Read)
	}
	if err := s.SetLine("a", 300, -1, 0); err == nil {
		t.Error("a bad line must be refused")
	}
}

// Opening one new chapter leaves the others New, and deleting keeps marks.
func TestNewLabelsAndDeleting(t *testing.T) {
	s := testStore(t)
	b := bookOf("a", 8, 8)
	for i := 4; i < 8; i++ {
		b.Chapters[i].New = true
	}
	b.Chapters[0].Wanted = true // being downloaded again
	must(t, s.Save(b))
	must(t, s.SetReading("a", 1), s.SetReading("a", 6))
	if b, _ = s.Load("a"); b.NewCount() != 3 || b.Chapters[5].New {
		t.Fatalf("new = %d", b.NewCount())
	}
	must(t, s.MarkRead("a", 7, 7, true))
	if b, _ = s.Load("a"); b.NewCount() != 2 {
		t.Errorf("marking read should clear New: %d", b.NewCount())
	}
	must(t, s.WriteChapter("a", 1, "text"), s.WriteTranslation("a", 1, "english"), s.MarkRead("a", 1, 1, true))
	if n, err := s.DeleteChapters("a", 1, 1); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	b, _ = s.Load("a")
	if c := b.Chapters[0]; c.State != StatePending || c.Wanted {
		t.Errorf("deleted chapter = %+v", c)
	}
	if _, err := s.ReadTranslation("a", 1); err == nil {
		t.Error("its translation should go too")
	}
	if r := s.Reading("a"); !r.HasRead(1) || r.Chapter != 6 {
		t.Errorf("deleting changed the place or marks: %+v", r)
	}
	must(t, s.ClearNew("a"))
	if b, _ = s.Load("a"); b.NewCount() != 0 {
		t.Errorf("new = %d after clearing", b.NewCount())
	}
}

// Two jobs changing the same book never undo each other, and a copy handed
// out by Load can be changed freely.
func TestUpdatesNeverUndoEachOther(t *testing.T) {
	s := testStore(t)
	b := bookOf("a", 60, 0)
	b.Vars = map[string]string{"id": "1"}
	must(t, s.Save(b))
	var wg sync.WaitGroup
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < 60; i += 3 {
				if _, err := s.Update("a", func(b *Book) error { b.Chapters[i].State = StateOK; return nil }); err != nil {
					t.Error(err)
				}
				if _, err := s.Load("a"); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	got, err := s.Load("a")
	must(t, err)
	if ok, _, _, _ := got.Counts(); ok != 60 {
		t.Fatalf("%d of 60 changes survived", ok)
	}
	got.Chapters[0].State, got.Vars["id"] = StateFailed, "changed"
	if again, _ := s.Load("a"); again.Chapters[0].State != StateOK || again.Vars["id"] != "1" {
		t.Error("changing a loaded book changed the next one loaded")
	}
	if _, err := s.Update("a", func(b *Book) error { b.Title = "x"; return os.ErrInvalid }); err == nil {
		t.Error("an error must be returned")
	}
	if again, _ := s.Load("a"); again.Title != "Book" {
		t.Error("a failed update was kept")
	}
	// Another program changing the file is noticed.
	again, _ := s.Load("a")
	again.Title = "Changed elsewhere"
	other, _ := Open(s.Root)
	must(t, other.Save(again))
	if now, _ := s.Load("a"); now.Title != "Changed elsewhere" {
		t.Errorf("title = %q", now.Title)
	}
}
