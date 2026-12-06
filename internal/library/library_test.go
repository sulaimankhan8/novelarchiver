package library

import (
	"fmt"
	"path/filepath"
	"testing"
)

func testStore(t testing.TB) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "lib"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func bookOf(slug string, n, saved int) *Book {
	b := &Book{Slug: slug, Title: "Book", URL: "https://x.test/" + slug, TOCMode: "list", Schema: Schema}
	for i := 1; i <= n; i++ {
		c := Chapter{Number: i, Index: i - 1, Title: fmt.Sprintf("Chapter %d: A title of ordinary length", i),
			URL: fmt.Sprintf("https://x.test/novels/%s/chapter-%d-a-title-of-ordinary-length", slug, i)}
		if i <= saved {
			c.State, c.Words = StateOK, 1800
		}
		b.Chapters = append(b.Chapters, c)
	}
	b.NextID = n + 1
	return b
}

// What recording one downloaded chapter costs in a very long novel.
func BenchmarkRecordChapter(b *testing.B) {
	s := testStore(b)
	if err := s.Save(bookOf("long", 5000, 0)); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := 0; k < 2; k++ {
			if _, err := s.Load("long"); err != nil {
				b.Fatal(err)
			}
		}
		if _, err := s.Update("long", func(bk *Book) error { bk.Chapters[i%5000].State = StateOK; return nil }); err != nil {
			b.Fatal(err)
		}
	}
}
