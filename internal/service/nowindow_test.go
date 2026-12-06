package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"novelarchiver/internal/browser"
	"novelarchiver/internal/library"
)

// On a phone the site window belongs to the app's screen. Android can close
// that screen while the app keeps running (listening, preparing audio), and
// then the window answers "Open InkShelfs to continue." Chapters asked for
// then must wait for the window, not be marked failed, and carry on once
// the app is open again.
func TestNoSiteWindowWaitsInsteadOfFailing(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Tales, but only through the site window.
	sitesJSON := strings.Replace(testSites, `"id":"tales","name":"Tales","domains":["tales.test"],"status":"verified","fetchMode":"http"`,
		`"id":"tales","name":"Tales","domains":["tales.test"],"status":"verified","fetchMode":"browser"`, 1)
	if err := os.WriteFile(filepath.Join(dir, "sites", "test.json"), []byte(sitesJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New(filepath.Join(dir, "library"))
	if err := a.ready(); err != nil {
		t.Fatal(err)
	}
	a.arch.Online = func() bool { return true }
	a.jobs.Online = func() bool { return true }
	t.Cleanup(a.Shutdown)
	w := &screenWindow{web: newWeb(), open: true}
	w.web.set(func() { w.web.novels["tales.test/long"] = 30 })
	a.SetBrowser(browser.NewDriven(w, browser.Options{}))
	a.StartJobs()

	link := "https://tales.test/long"
	if _, err := a.DiscoverNovel(link); err != nil {
		t.Fatal(err)
	}
	r, err := a.StartScrape(ScrapeOptions{URL: link})
	if err != nil {
		t.Fatal(err)
	}
	slug := fmt.Sprint(r["slug"])
	until(t, "a few chapters", func() bool { return saved(t, a, slug) >= 5 })
	w.setOpen(false) // Android closed the app's screen
	time.Sleep(20 * time.Second)
	b := book(t, a, slug)
	failed := 0
	for _, c := range b.Chapters {
		if c.State == library.StateFailed {
			failed++
		}
	}
	if failed > 0 {
		t.Errorf("%d chapters were marked failed while the app's screen was closed (%q)", failed, b.Chapters[len(b.Chapters)-1].Error)
	}
	t.Logf("while closed: job is %q, %d saved, %d failed", a.state("download", slug), saved(t, a, slug), failed)
	if st := a.state("download", slug); st != "waiting" {
		t.Errorf("the download is %q while the app's screen is closed, not waiting", st)
	}
	w.setOpen(true) // the app is opened again
	a.WindowBack()
	until(t, "every chapter, once the app is open", func() bool { return saved(t, a, slug) == 30 })
}

// screenWindow is the phone's site window: it serves the pretend web while
// the app's screen is open, and answers as CoreHost does when it isn't.
type screenWindow struct {
	web  *web
	mu   sync.Mutex
	open bool
	url  string
}

func (s *screenWindow) setOpen(v bool) { s.mu.Lock(); s.open = v; s.mu.Unlock() }

func (s *screenWindow) gone() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.open {
		return errors.New(browser.NoWindow)
	}
	return nil
}

func (s *screenWindow) Load(u string) (string, error) {
	if err := s.gone(); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.url = u
	s.mu.Unlock()
	return fmt.Sprintf(`{"url":%q,"title":"Tales"}`, u), nil
}

func (s *screenWindow) Current() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf(`{"url":%q,"title":"Tales"}`, s.url)
}

func (s *screenWindow) Fetch(u string) (string, error) {
	if err := s.gone(); err != nil {
		return "", err
	}
	p, err := s.web.Get(context.Background(), u, "")
	if err != nil {
		return fmt.Sprintf(`{"status":404,"url":%q,"body":""}`, u), nil
	}
	return fmt.Sprintf(`{"status":200,"url":%q,"body":%q,"contentType":"text/html"}`, u, string(p.Body)), nil
}

func (s *screenWindow) Capture() (string, error) {
	if err := s.gone(); err != nil {
		return "", err
	}
	s.mu.Lock()
	u := s.url
	s.mu.Unlock()
	p, err := s.web.Get(context.Background(), u, "")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`{"url":%q,"body":%q,"ready":"complete"}`, u, string(p.Body)), nil
}

func (s *screenWindow) Show(bool)     {}
func (s *screenWindow) Visible() bool { return false }
