package service

import (
	"path/filepath"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/manga"
)

// Updates offers Download only for new chapters that can be downloaded now.
// Counting paid or waiting ones kept it there after everything was saved.
func TestNewChaptersThatCanBeDownloaded(t *testing.T) {
	a := openTest(t, t.TempDir(), false)
	ch := func(n int, state string, isNew, wanted bool) library.Chapter {
		return library.Chapter{Number: n, State: state, New: isNew, Wanted: wanted}
	}
	b := &library.Book{Slug: "demo", Title: "Demo", URL: "https://example.com/demo", Chapters: []library.Chapter{
		ch(1, library.StateOK, false, false),
		ch(2, library.StatePending, false, false), // not new
		ch(3, library.StateOK, true, false),
		ch(4, library.StateLocked, true, false),
		ch(5, library.StateGone, true, false),
		ch(6, library.StatePending, true, true), // already waiting
		ch(7, library.StatePending, true, false),
		ch(8, library.StateFailed, true, false), // it can be tried again
	}}
	if err := a.store.Save(b); err != nil {
		t.Fatal(err)
	}
	check := func(saved, paid, get int) {
		t.Helper()
		l, err := a.GetNovels()
		if err != nil || len(l) != 1 {
			t.Fatalf("%d novels: %v", len(l), err)
		}
		if it := l[0]; it.NewCount != 6 || it.NewSaved != saved || it.NewPaid != paid || it.NewGet != get {
			t.Errorf("%d new: %d saved, %d paid, %d to download; want 6: %d, %d, %d", it.NewCount, it.NewSaved, it.NewPaid, it.NewGet, saved, paid, get)
		}
	}
	check(1, 1, 2)
	// Once those are saved, the paid one mustn't keep Download there.
	for _, i := range []int{5, 6, 7} {
		b.Chapters[i].State, b.Chapters[i].Wanted = library.StateOK, false
	}
	if err := a.store.Save(b); err != nil {
		t.Fatal(err)
	}
	check(4, 1, 0)
}

func TestNewMangaChaptersThatCanBeDownloaded(t *testing.T) {
	m, err := manga.NewService(filepath.Join(t.TempDir(), "library"), manga.ServiceOptions{NoBrowser: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	b := &manga.Book{Slug: "demo", Title: "Demo", Chapters: []manga.Chapter{
		{Key: 1, Number: 1, State: manga.StateOK, New: true},
		{Key: 2, Number: 2, New: true},
		{Key: 3, Number: 3, New: true, Wanted: true},
		{Key: 4, Number: 4, New: true, Removed: true},
		{Key: 5, Number: 5},
	}}
	if err := m.Store().Save(b); err != nil {
		t.Fatal(err)
	}
	l, err := m.Library()
	if err != nil || len(l) != 1 {
		t.Fatalf("%d series: %v", len(l), err)
	}
	if it := l[0]; it.NewSaved != 1 || it.NewGet != 1 {
		t.Errorf("%d saved, %d to download; want 1 and 1", it.NewSaved, it.NewGet)
	}
}
