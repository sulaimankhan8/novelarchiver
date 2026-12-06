package service

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"novelarchiver/internal/library"
)

// A site that behaves like a real one under load: each page takes a while,
// and it answers 429 when asked too fast. The app's real fetcher (per-site
// limits, delays, retries) sits in front of it. Many novels are queued at
// once, with and without pause/play pressed over and over, and no chapter
// that exists may end up failed.
//
// Slow (about a minute), so it only runs with INKSHELFS_STRESS=1.
func TestManyDownloadsAndPausePlay(t *testing.T) {
	if os.Getenv("INKSHELFS_STRESS") == "" {
		t.Skip("set INKSHELFS_STRESS=1 to run")
	}
	for _, spam := range []bool{false, true} {
		t.Run(fmt.Sprintf("pausePlay=%v", spam), func(t *testing.T) { stress(t, spam) })
	}
}

type strictSite struct {
	srv      *httptest.Server
	inFlight atomic.Int32
	mu       sync.Mutex
	last     time.Time
	served   atomic.Int32
	refused  atomic.Int32
}

const stressNovels, stressChapters = 6, 25

func newStrictSite() *strictSite {
	s := &strictSite{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// More than 3 at once, or two requests within 150 ms: refused, as
		// real sites (and Cloudflare in front of them) do.
		n := s.inFlight.Add(1)
		defer s.inFlight.Add(-1)
		s.mu.Lock()
		tooSoon := time.Since(s.last) < 150*time.Millisecond
		s.last = time.Now()
		s.mu.Unlock()
		if n > 3 || tooSoon {
			s.refused.Add(1)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		time.Sleep(time.Duration(60+rand.Intn(140)) * time.Millisecond)
		s.served.Add(1)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		var b strings.Builder
		if len(parts) == 1 {
			fmt.Fprintf(&b, `<h1>Book %s</h1><p class="by">Pen Name</p><p class="status">Ongoing</p><div id="list">`, parts[0])
			for i := 1; i <= stressChapters; i++ {
				fmt.Fprintf(&b, `<a href="/%s/c%d">Chapter %d: Part %d</a>`, parts[0], i, i, i)
			}
			b.WriteString("</div>")
		} else {
			fmt.Fprintf(&b, `<a class="up" href="/%s">up</a><div id="text"><p>%s</p></div>`, parts[0], strings.Repeat("The text of "+r.URL.Path+". ", 30))
		}
		fmt.Fprintf(w, "<html><body>%s</body></html>", b.String())
	}))
	return s
}

func stress(t *testing.T, spam bool) {
	site := newStrictSite()
	defer site.srv.Close()
	dir := t.TempDir()
	profile := `{"sites":[{"id":"strict","name":"Strict","domains":["127.0.0.1"],"status":"verified","fetchMode":"http",
  "input":{"novelUrl":"^http://127\\.0\\.0\\.1:\\d+/(?<slug>[a-z0-9-]+)/?$","chapterUrl":"^http://127\\.0\\.0\\.1:\\d+/(?<slug>[a-z0-9-]+)/(?<ch>c[0-9]+)$","novelFromChapter":"a.up@href"},
  "novel":{"title":"h1","author":".by","status":".status"},"toc":{"strategy":"inline","items":"#list a"},
  "chapter":{"content":"#text","next":"a.next@href"}}]}`
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sites", "strict.json"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(filepath.Join(dir, "library"))
	if err := a.ready(); err != nil {
		t.Fatal(err)
	}
	a.arch.Online = func() bool { return true }
	a.jobs.Online = func() bool { return true }
	defer a.Shutdown()
	a.StartJobs()

	start := time.Now()
	var slugs []string
	for i := 0; i < stressNovels; i++ {
		link := fmt.Sprintf("%s/novel-%d", site.srv.URL, i)
		if _, err := a.DiscoverNovel(link); err != nil {
			t.Fatal(err)
		}
		r, err := a.StartScrape(ScrapeOptions{URL: link})
		if err != nil {
			t.Fatal(err)
		}
		slugs = append(slugs, fmt.Sprint(r["slug"]))
	}
	stop := make(chan struct{})
	presses := 0
	if spam {
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Duration(80+rand.Intn(200)) * time.Millisecond):
				}
				js := a.GetJobs().Jobs
				if len(js) == 0 {
					continue
				}
				j := js[rand.Intn(len(js))]
				_ = a.JobAction("pause", j.ID)
				time.Sleep(time.Duration(50+rand.Intn(300)) * time.Millisecond)
				_ = a.JobAction("resume", j.ID)
				presses += 2
			}
		}()
		time.Sleep(8 * time.Second)
		close(stop)
		time.Sleep(400 * time.Millisecond)
		for _, j := range a.GetJobs().Jobs { // anything left paused carries on
			_ = a.JobAction("resume", j.ID)
		}
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) && len(a.GetJobs().Jobs) > 0 {
		time.Sleep(200 * time.Millisecond)
	}
	if left := a.GetJobs().Jobs; len(left) > 0 {
		for _, j := range left {
			t.Logf("still in the list: %s %s %s %s", j.Slug, j.Kind, j.State, j.Message)
		}
	}
	ok, failed := 0, 0
	reasons := map[string]int{}
	for _, slug := range slugs {
		b, err := a.store.Load(slug)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range b.Chapters {
			switch c.State {
			case library.StateOK:
				ok++
			case library.StateFailed:
				failed++
				reasons[c.Error]++
			}
		}
	}
	t.Logf("pause/play presses: %d; saved %d of %d, failed %d in %s; site served %d, refused %d (429)",
		presses, ok, stressNovels*stressChapters, failed, time.Since(start).Round(time.Second), site.served.Load(), site.refused.Load())
	for r, n := range reasons {
		t.Logf("  failed x%d: %s", n, r)
	}
	if failed > 0 || ok != stressNovels*stressChapters {
		t.Errorf("%d chapters failed and %d of %d saved", failed, ok, stressNovels*stressChapters)
	}
}
