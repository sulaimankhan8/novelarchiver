package library

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A book's size follows every kind of change to its files.
func TestSizeFollowsChanges(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &Book{Slug: "demo", Title: "Demo", Schema: Schema, Chapters: []Chapter{{Number: 1, State: StateOK}, {Number: 2, State: StateOK}}}
	text := strings.Repeat("a", 1000)
	for i := 1; i <= 2; i++ {
		if err := s.WriteChapter("demo", i, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(b); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root, "demo")
	old := time.Now().Add(-time.Hour)
	// settle makes the folders look as if nothing had changed for a while.
	settle := func() int64 {
		for _, d := range []string{dir, filepath.Join(dir, "chapters"), s.ImageDir("demo")} {
			if err := os.Chtimes(d, old, old); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		n := s.Size("demo")
		v, _ := s.sizes.Load("demo")
		if !v.(bookSize).current() {
			t.Fatalf("the size isn't remembered: %v, folders %v", v.(bookSize).at, v.(bookSize).dirs)
		}
		return n
	}

	n := settle()
	if err := s.WriteChapter("demo", 1, text+text); err != nil {
		t.Fatal(err)
	}
	if got := s.Size("demo"); got != n+1000 {
		t.Errorf("after replacing a chapter: %d, want %d", got, n+1000)
	}
	// Two changes in a row, with nothing in between to tell them apart.
	for i := 0; i < 2; i++ {
		if err := s.WriteChapter("demo", 1, text+strings.Repeat("b", i*10)); err != nil {
			t.Fatal(err)
		}
		if got := s.Size("demo"); got != n+int64(i*10) {
			t.Errorf("change %d: %d, want %d", i, got, n+int64(i*10))
		}
	}
	n = settle()
	if err := os.MkdirAll(s.ImageDir("demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.ImageDir("demo"), "a.jpg"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.Size("demo"); got != n+1000 {
		t.Errorf("after saving an image: %d, want %d", got, n+1000)
	}
	settle()
	if _, err := s.DeleteChapters("demo", 2, 2); err != nil {
		t.Fatal(err)
	}
	var want int64
	_ = filepath.Walk(dir, func(_ string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() {
			want += i.Size()
		}
		return nil
	})
	if got := s.Size("demo"); got != want {
		t.Errorf("after deleting a chapter: %d, want %d", got, want)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := s.Size("demo"); got != 0 {
		t.Errorf("after removing the book: %d", got)
	}
}

func BenchmarkSize(b *testing.B) {
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		p := filepath.Join(s.Root, "demo", "chapters", fmt.Sprintf("%04d.html", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for _, d := range []string{"demo", "demo/chapters"} {
		_ = os.Chtimes(filepath.Join(s.Root, d), old, old)
	}
	for _, c := range []struct {
		name   string
		forget bool
	}{{"remembered", false}, {"added up", true}} {
		b.Run(c.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if c.forget {
					s.sizes.Delete("demo")
				}
				s.Size("demo")
			}
		})
	}
}
