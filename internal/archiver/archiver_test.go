package archiver

import (
	"path/filepath"
	"reflect"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/source"
)

func TestBookFromNovelKeepsRemovedChapters(t *testing.T) {
	st, err := library.Open(filepath.Join(t.TempDir(), "lib"))
	if err != nil {
		t.Fatal(err)
	}
	old := &library.Book{Slug: "n", URL: "https://x.test/n", Title: "N", TOCMode: "list", Chapters: []library.Chapter{
		{Number: 1, URL: "https://x.test/1", State: library.StateOK},
		{Number: 2, URL: "https://x.test/2", State: library.StateOK}, // removed on the site
		{Number: 3, URL: "https://x.test/3", State: library.StateOK},
		{Number: 4, URL: "https://x.test/4-old", State: library.StateOK}, // number reused by a new chapter
	}}
	if err := st.Save(old); err != nil {
		t.Fatal(err)
	}
	a := &Archiver{Store: st}
	b, err := a.BookFromNovel(&source.Novel{URL: "https://x.test/n", Title: "N", TOCMode: "list", Chapters: []source.ChapterRef{
		{Number: 1, URL: "https://x.test/1"},
		{Number: 3, URL: "https://x.test/3"},
		{Number: 4, URL: "https://x.test/4-new"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var nums []int
	removed := map[int]bool{}
	for _, c := range b.Chapters {
		nums = append(nums, c.Number)
		removed[c.Number] = c.Removed
	}
	if len(nums) != 5 || nums[0] != 1 || nums[1] != 2 || nums[2] != 3 || nums[3] != 4 || nums[4] != 5 {
		t.Fatalf("chapters = %v, want 1 2 3 4 5", nums)
	}
	if !removed[2] || !removed[4] || removed[1] || removed[3] || removed[5] {
		t.Fatalf("removed flags = %v, want 2 and the old 4 kept as removed", removed)
	}
	if c := b.Chapters[4]; c.State != "" || c.URL != "https://x.test/4-new" || c.ID() != 5 {
		t.Fatalf("the new chapter must be its own chapter, not saved yet: %+v", c)
	}
}

func TestTextOfIgnoresMarkupAndImagePaths(t *testing.T) {
	a := `<h1 class="ch-title">One</h1>
<p>Hello   <b>world</b></p><img src="img/abc.jpg">`
	b := `<h1 class="ch-title">One</h1><p>Hello world</p><img src="https://cdn.test/abc.jpg">`
	if TextOf(a) != TextOf(b) {
		t.Fatalf("%q != %q", TextOf(a), TextOf(b))
	}
	if TextOf(a) == TextOf(`<h1>One</h1><p>Hello there</p>`) {
		t.Fatal("changed text must differ")
	}
}

func TestWant(t *testing.T) {
	mk := func() *library.Book {
		return &library.Book{Chapters: []library.Chapter{
			{Number: 1, State: library.StateOK},
			{Number: 2, State: library.StateFailed},
			{Number: 3},
			{Number: 4, State: library.StateFailed},
			{Number: 5, State: library.StateLocked},
			{Number: 6, State: library.StateGone},
			{Number: 7, State: library.StateOK, Removed: true},
			{Number: 8},
		}}
	}
	for _, tc := range []struct {
		pick Pick
		want []int
	}{
		{Pick{}, []int{2, 3, 4, 8}},
		{Pick{Failed: true}, []int{2, 4}},
		{Pick{From: 3, To: 4}, []int{3, 4}},
		{Pick{From: 3, Next: 2}, []int{3, 4}},
		{Pick{Redo: true}, []int{1, 2, 3, 4, 6, 8}},
	} {
		b := mk()
		n := Want(b, tc.pick)
		var got []int
		for _, c := range b.Chapters {
			if c.Wanted {
				got = append(got, c.Number)
			}
		}
		if n != len(tc.want) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v picked %v (%d), want %v", tc.pick, got, n, tc.want)
		}
		Unwant(b)
		if HasWork(b) {
			t.Errorf("%+v: work left after Unwant", tc.pick)
		}
	}
}
