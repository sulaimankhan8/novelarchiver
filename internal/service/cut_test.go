package service

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"novelarchiver/internal/library"
)

// The connection drops in the middle of a download, then comes back. What
// the download says meanwhile must be true (not "Downloading" while nothing
// is), no chapter may be marked failed for it, and it must carry on by
// itself afterwards.
//
// Slow (minutes: real time-outs), so it only runs with INKSHELFS_STRESS=1.
func TestConnectionCutMidDownload(t *testing.T) {
	if os.Getenv("INKSHELFS_STRESS") == "" {
		t.Skip("set INKSHELFS_STRESS=1 to run")
	}
	// stall and reset: the phone knows the connection went. deadwifi: it
	// thinks it's still online, but nothing comes back.
	for _, how := range []string{"stall", "reset", "deadwifi"} {
		t.Run(how, func(t *testing.T) { cutRun(t, how) })
	}
}

func cutRun(t *testing.T, how string) {
	const chapters = 30
	var cut atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cut.Load() {
			if how == "reset" { // the connection drops
				if hj, ok := w.(http.Hijacker); ok {
					if c, _, err := hj.Hijack(); err == nil {
						if tc, ok := c.(*net.TCPConn); ok {
							tc.SetLinger(0)
						}
						c.Close()
						return
					}
				}
			}
			for cut.Load() { // nothing comes back, as on a dead Wi-Fi
				select {
				case <-r.Context().Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}
		time.Sleep(40 * time.Millisecond)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		var b strings.Builder
		if len(parts) == 1 {
			fmt.Fprintf(&b, `<h1>Book %s</h1><p class="by">Pen Name</p><p class="status">Ongoing</p><div id="list">`, parts[0])
			for i := 1; i <= chapters; i++ {
				fmt.Fprintf(&b, `<a href="/%s/c%d">Chapter %d: Part %d</a>`, parts[0], i, i, i)
			}
			b.WriteString("</div>")
		} else {
			fmt.Fprintf(&b, `<a class="up" href="/%s">up</a><div id="text"><p>%s</p></div>`, parts[0], strings.Repeat("Text of "+r.URL.Path+". ", 30))
		}
		fmt.Fprintf(w, "<html><body>%s</body></html>", b.String())
	}))
	defer srv.Close()

	dir := t.TempDir()
	profile := `{"sites":[{"id":"cut","name":"Cut","domains":["127.0.0.1"],"status":"verified","fetchMode":"http",
  "input":{"novelUrl":"^http://127\\.0\\.0\\.1:\\d+/(?<slug>[a-z0-9-]+)/?$","chapterUrl":"^http://127\\.0\\.0\\.1:\\d+/(?<slug>[a-z0-9-]+)/(?<ch>c[0-9]+)$","novelFromChapter":"a.up@href"},
  "novel":{"title":"h1","author":".by","status":".status"},"toc":{"strategy":"inline","items":"#list a"},
  "chapter":{"content":"#text","next":"a.next@href"}}]}`
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sites", "cut.json"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(filepath.Join(dir, "library"))
	if err := a.ready(); err != nil {
		t.Fatal(err)
	}
	// The phone says whether there's a connection: here, whether it's cut.
	online := func() bool { return how == "deadwifi" || !cut.Load() }
	a.arch.Online, a.jobs.Online = online, online
	defer a.Shutdown()
	a.StartJobs()

	link := srv.URL + "/long"
	if _, err := a.DiscoverNovel(link); err != nil {
		t.Fatal(err)
	}
	r, err := a.StartScrape(ScrapeOptions{URL: link})
	if err != nil {
		t.Fatal(err)
	}
	slug := fmt.Sprint(r["slug"])
	count := func() (ok, failed int) {
		b, _ := a.store.Load(slug)
		for _, c := range b.Chapters {
			switch c.State {
			case library.StateOK:
				ok++
			case library.StateFailed:
				failed++
			}
		}
		return
	}
	shows := func() string {
		for _, j := range a.GetJobs().Jobs {
			if j.Slug == slug {
				return fmt.Sprintf("%s/%s %q", j.State, j.Why, j.Message)
			}
		}
		return "finished"
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok, _ := count(); ok >= 5 {
			break
		}
	}
	cut.Store(true)
	start := time.Now()
	var said []string
	honestAt := time.Duration(-1)
	for time.Since(start) < 75*time.Second {
		s := shows()
		if len(said) == 0 || said[len(said)-1] != s {
			said = append(said, s)
			t.Logf("%5.1fs  %s", time.Since(start).Seconds(), s)
		}
		honest := "waiting/offline"
		if how == "deadwifi" {
			honest = "running/stalled"
		}
		if honestAt < 0 && strings.HasPrefix(s, honest) {
			honestAt = time.Since(start)
		}
		time.Sleep(250 * time.Millisecond)
	}
	ok, failed := count()
	t.Logf("cut for 75 s: %d saved, %d failed", ok, failed)
	if failed > 0 {
		t.Errorf("%d chapters were marked failed because the connection dropped", failed)
	}
	if honestAt < 0 || honestAt > 20*time.Second {
		t.Errorf("it never said what was going on within 20 s (it said %v)", said)
	}
	cut.Store(false)
	back := time.Now()
	for time.Since(back) < 60*time.Second {
		if ok, _ := count(); ok == chapters {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	ok, failed = count()
	t.Logf("connection back: %d saved, %d failed after %s; it says %s", ok, failed, time.Since(back).Round(time.Second), shows())
	if ok != chapters {
		t.Errorf("only %d of %d saved a minute after the connection came back", ok, chapters)
	}
}
