package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"novelarchiver/internal/fetch"
)

// worker runs jobs that work chapter by chapter until they're told to end.
type worker struct {
	t        *testing.T
	l        *List
	mu       sync.Mutex
	end      map[string]chan error // by slug
	chapters map[string]*atomic.Int64
	starts   map[string]int
	forgot   []string
}

func newWorker(t *testing.T, path string) *worker {
	w := &worker{t: t, l: New(path), end: map[string]chan error{}, chapters: map[string]*atomic.Int64{}, starts: map[string]int{}}
	r := Runner{
		Run: func(ctx context.Context, h *Handle) (any, error) {
			slug := h.Job().Slug
			end, n := w.of(slug)
			w.mu.Lock()
			w.starts[slug]++
			w.mu.Unlock()
			for {
				if err := h.Gate(ctx); err != nil {
					return nil, err
				}
				n.Add(1)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case err := <-end:
					return "done", err
				case <-time.After(5 * time.Millisecond):
				}
			}
		},
		Forget: func(j Job) {
			w.mu.Lock()
			w.forgot = append(w.forgot, j.Slug)
			w.mu.Unlock()
		},
		Explain: func(err error) string { return "explained: " + err.Error() },
	}
	w.l.Handle("novel", r)
	w.l.Handle("manga", r)
	t.Cleanup(w.l.Stop)
	return w
}

func (w *worker) of(slug string) (chan error, *atomic.Int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.end[slug] == nil {
		w.end[slug], w.chapters[slug] = make(chan error, 1), &atomic.Int64{}
	}
	return w.end[slug], w.chapters[slug]
}

func (w *worker) finish(slug string, err error) {
	end, _ := w.of(slug)
	end <- err
}

func (w *worker) add(media, kind, slug, site string) int {
	return w.l.Add(Job{Media: media, Kind: kind, Slug: slug, Site: site, Title: slug}, true).ID
}

func (w *worker) state(slug string) string {
	for _, j := range w.l.Snapshot().Jobs {
		if j.Slug == slug {
			if j.Why != "" {
				return j.State + "/" + j.Why
			}
			return j.State
		}
	}
	return "gone"
}

func (w *worker) wait(slug, want string) {
	w.t.Helper()
	until(w.t, func() bool { return w.state(slug) == want }, func() string {
		return fmt.Sprintf("%s is %s, want %s", slug, w.state(slug), want)
	})
}

func until(t *testing.T, ok func() bool, what func() string) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what())
}

// working reports whether a job is getting through chapters.
func (w *worker) working(slug string) bool {
	_, n := w.of(slug)
	before := n.Load()
	time.Sleep(60 * time.Millisecond)
	return n.Load() > before+2
}

// T10: a long download on one site doesn't hold up a check on another, and
// on the same site the download waits while the check runs.
func TestChecksDontWaitForDownloads(t *testing.T) {
	w := newWorker(t, "")
	w.l.Start()
	w.add("novel", Download, "long", "A")
	w.wait("long", Running)

	w.add("novel", Check, "other", "B")
	w.wait("other", Running)
	if !w.working("other") || !w.working("long") {
		t.Error("different sites should both be working")
	}
	w.finish("other", nil)
	w.wait("other", "gone")

	w.add("novel", Check, "same-site", "A")
	w.wait("same-site", Running)
	time.Sleep(30 * time.Millisecond) // the chapter in hand finishes
	if !w.working("same-site") || w.working("long") {
		t.Error("on one site, the download should wait for the check")
	}
	if w.state("long") != Running {
		t.Errorf("it's only waiting its turn: %s", w.state("long"))
	}
	w.finish("same-site", nil)
	w.wait("same-site", "gone")
	until(t, func() bool { return w.working("long") },
		func() string { return "the download should carry on after the check" })
}

func TestOneJobPerSiteAndThreeAtOnce(t *testing.T) {
	w := newWorker(t, "")
	w.l.Start()
	w.add("novel", Download, "a", "A")
	w.add("novel", Download, "a2", "A")
	w.add("manga", Download, "b", "B")
	w.add("novel", Download, "c", "C")
	w.add("manga", Download, "d", "D")
	for _, s := range []string{"a", "b", "c"} {
		w.wait(s, Running)
	}
	if w.state("a2") != Waiting || w.state("d") != Waiting {
		t.Fatalf("a2 %s, d %s; both should wait", w.state("a2"), w.state("d"))
	}

	// With a check on a fourth site, the last download to start waits, so
	// 3 are at work.
	w.add("novel", Check, "e", "E")
	w.wait("e", Running)
	until(t, func() bool { return w.working("a") && w.working("b") && w.working("e") && !w.working("c") },
		func() string { return "the check should take the place of the last download" })
	w.finish("e", nil)
	w.wait("e", "gone")

	w.finish("b", nil)
	w.wait("d", Running) // a2 is first in line, but its site is busy
	if w.state("a2") != Waiting {
		t.Errorf("a2 %s", w.state("a2"))
	}
	w.finish("a", nil)
	w.wait("a2", Running)
	if got := w.l.Snapshot().Finished; len(got) != 3 || got[0].Slug != "a" || got[0].Data != "done" || got[2].Slug != "e" {
		t.Errorf("finished = %+v, want a, b and the check, newest first", got)
	}
}

func TestDownloadsDontWaitForEdits(t *testing.T) {
	w := newWorker(t, "")
	w.l.Start()
	w.add("novel", Edits, "edits", "A")
	w.wait("edits", Running)
	w.add("novel", Download, "dl", "A")
	w.wait("dl", Running)
	w.wait("edits", Waiting)
	w.finish("dl", nil)
	w.wait("edits", Running)
	if w.starts["edits"] != 2 {
		t.Errorf("started %d times", w.starts["edits"])
	}
}

// T2 (the list's part) and C4: what was running carries on after a restart,
// what you paused doesn't, and their order is kept.
func TestListSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	w := newWorker(t, path)
	w.l.Start()
	w.add("novel", Download, "running", "A")
	w.add("novel", Download, "second", "A")
	w.add("novel", Download, "third", "A")
	mine := w.add("manga", Download, "mine", "B")
	limit := w.add("manga", Download, "limit", "C")
	needs := w.add("novel", Download, "needs", "D") // a fourth: waits for a place
	w.wait("running", Running)
	w.l.Pause(mine)
	w.wait("mine", Paused+"/"+ByYou)
	w.wait("needs", Running)
	w.finish("needs", &fetch.CheckError{URL: "https://www.d.test/x"})
	w.wait("needs", Needs)
	w.l.Add(Job{Media: "novel", Kind: Check, Slug: "auto", Site: "Z", Auto: true}, false)
	w.l.mu.Lock()
	w.l.pause(w.l.find(limit), Limit)
	w.l.mu.Unlock()
	w.l.Move(w.l.Snapshot().Jobs[2].ID, -5)
	w.l.Stop()

	w2 := newWorker(t, path)
	var order []string
	for _, j := range w2.l.Snapshot().Jobs {
		order = append(order, j.Slug+" "+j.State)
	}
	want := "[running waiting third waiting second waiting mine paused limit waiting needs needs]"
	if fmt.Sprint(order) != want {
		t.Errorf("after a restart: %v\nwant %s", order, want)
	}
	w2.l.Start()
	w2.wait("running", Running)
	w2.wait("limit", Running)
	time.Sleep(30 * time.Millisecond)
	if w2.state("mine") != Paused+"/"+ByYou || w2.state("needs") != Needs {
		t.Errorf("mine %s, needs %s", w2.state("mine"), w2.state("needs"))
	}
	// T/P10: it waits as long as it takes, then carries on.
	w2.l.Verified("https://other.test/")
	if w2.state("needs") != Needs {
		t.Error("a check at another site isn't this one's")
	}
	w2.l.Verified("https://d.test/")
	w2.wait("needs", Running)
	w2.l.Resume(mine)
	if id := w2.add("novel", Download, "fresh", "Q"); id <= needs {
		t.Errorf("ID %d was used before", id)
	}
}

func TestDamagedListIsKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	if err := os.WriteFile(path, []byte(`{"jobs":[{"id":1,`), 0o644); err != nil {
		t.Fatal(err)
	}
	if l := New(path); len(l.Snapshot().Jobs) != 0 {
		t.Error("should start empty")
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Error("the damaged file should be kept:", err)
	}
}

func TestAskingForTheSameWorkJoinsIt(t *testing.T) {
	w := newWorker(t, "")
	w.l.Start()
	id := w.add("novel", Download, "a", "A")
	w.wait("a", Running)
	again := w.l.Add(Job{Media: "novel", Kind: Download, Slug: "a"}, true)
	if again.ID != id || again.Status != Running {
		t.Fatalf("again = %+v", again)
	}
	// Something was asked for while it ran, so it looks once more.
	w.finish("a", nil)
	until(t, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.starts["a"] == 2 }, func() string { return "it didn't look again" })
	w.finish("a", nil)
	w.wait("a", "gone")

	// New chapters found by a check don't wake a download you paused.
	id = w.add("novel", Download, "b", "A")
	w.wait("b", Running)
	w.l.Pause(id)
	w.wait("b", Paused+"/"+ByYou)
	if got := w.l.Add(Job{Media: "novel", Kind: Download, Slug: "b"}, false); got.ID != id || got.Status != Paused {
		t.Errorf("by itself = %+v", got)
	}
	w.wait("b", Paused+"/"+ByYou)
	w.add("novel", Download, "b", "A") // you asked for it
	w.wait("b", Running)

	// A pasted link is the same work however it's written.
	l := New("")
	x := l.Add(Job{Media: "novel", Kind: Download, URL: "https://www.example.com/n/"}, true)
	y := l.Add(Job{Media: "novel", Kind: Download, URL: "http://example.com/n"}, true)
	if x.ID != y.ID {
		t.Errorf("%v %v", x, y)
	}
}

func TestProblemsAndCancelling(t *testing.T) {
	w := newWorker(t, "")
	old := retryEvery
	retryEvery = 10 * time.Millisecond
	defer func() { w.l.Stop(); retryEvery = old }()
	var online, wifi atomic.Bool
	online.Store(false)
	wifi.Store(true)
	w.l.Online = online.Load
	w.l.MayDownload = wifi.Load
	w.l.Start()

	bad := w.add("novel", Download, "bad", "A")
	w.wait("bad", Running)
	w.finish("bad", errors.New("HTTP 500"))
	w.wait("bad", Problem)
	if j := w.l.Snapshot().Jobs[0]; j.Error != "explained: HTTP 500" {
		t.Errorf("error = %q", j.Error)
	}
	w.l.Resume(bad)
	w.wait("bad", Running)
	if len(w.forgot) != 0 {
		t.Error("nothing was cancelled yet")
	}
	w.l.Cancel(bad)
	w.wait("bad", "gone")
	if fmt.Sprint(w.forgot) != "[bad]" {
		t.Errorf("forgot %v", w.forgot)
	}

	// Offline: it waits, and carries on by itself.
	w.add("novel", Download, "net", "A")
	w.wait("net", Running)
	w.finish("net", fetch.ErrOffline)
	w.wait("net", Waiting+"/"+Offline)
	time.Sleep(50 * time.Millisecond)
	if w.state("net") != Waiting+"/"+Offline {
		t.Errorf("still offline, but %s", w.state("net"))
	}
	online.Store(true)
	w.wait("net", Running)

	// Wi-Fi: downloads wait, checks don't, and one job can be let through.
	wifi.Store(false)
	w.wait("net", Running+"/"+WiFi)
	w.add("novel", Check, "chk", "B")
	w.wait("chk", Running)
	if !w.working("chk") || w.working("net") {
		t.Error("only the check should be working")
	}
	w.finish("chk", nil)
	id := w.add("manga", Download, "once", "C")
	w.wait("once", Running+"/"+WiFi)
	w.l.UseMobile(id)
	w.wait("once", Running)
	if !w.working("once") || w.working("net") {
		t.Error("only the job let through should be working")
	}
	wifi.Store(true)
	w.wait("net", Running)

	// Storage full pauses everything; "Resume all" resumes the same jobs.
	mine := w.add("novel", Download, "mine", "D")
	w.wait("mine", Running)
	w.l.Pause(mine)
	w.wait("mine", Paused+"/"+ByYou)
	w.finish("once", fmt.Errorf("saving: %w", full()))
	w.wait("once", Paused+"/"+Storage)
	w.wait("net", Paused+"/"+Storage)
	w.l.ResumeAll(true)
	w.wait("once", Running)
	w.wait("net", Running)
	if w.state("mine") != Paused+"/"+ByYou {
		t.Errorf("the one you paused should stay paused: %s", w.state("mine"))
	}
	w.l.Drop("manga", "once")
	if w.state("once") != "gone" || w.l.Busy("manga", "once") {
		t.Error("a removed book's job must have stopped")
	}
}

func full() error {
	if os.PathSeparator == '\\' {
		return syscall.Errno(112)
	}
	return syscall.ENOSPC
}

// A crash inside one job is that job's problem, and OnChange hears about
// the last bit of progress.
func TestCrashAndProgress(t *testing.T) {
	l := New("")
	defer l.Stop()
	var last atomic.Int64
	l.OnChange = func(s Snapshot) {
		for _, j := range s.Jobs {
			last.Store(int64(j.Done))
		}
	}
	end := make(chan struct{})
	l.Handle("novel", Runner{Run: func(ctx context.Context, h *Handle) (any, error) {
		for i := 1; i <= 100; i++ {
			h.Set(func(j *Job) { j.Done = i })
		}
		<-end
		panic("oops")
	}})
	l.Start()
	l.Add(Job{Media: "novel", Kind: Download, Slug: "a"}, true)
	until(t, func() bool { return last.Load() == 100 }, func() string { return fmt.Sprint("last progress heard: ", last.Load()) })
	close(end)
	until(t, func() bool { s := l.Snapshot(); return len(s.Jobs) == 1 && s.Jobs[0].State == Problem }, func() string { return "no problem shown" })
}

// A job that's asked for again while it runs is run again. What it did the
// first time is still its result, even if nothing was left the second time.
func TestAskedForAgainKeepsItsResult(t *testing.T) {
	for _, c := range []struct {
		name string
		runs []any // what each run returns
		want any
	}{
		{"nothing left the second time", []any{3, nil}, 3},
		{"more the second time", []any{3, 2}, 5},
		{"nothing the first time", []any{nil, 2}, 2},
		{"three runs", []any{3, nil, 4}, 7},
		{"nothing at all", []any{nil, nil}, nil},
	} {
		l := New(filepath.Join(t.TempDir(), "jobs.json"))
		started, end, n := make(chan struct{}), make(chan struct{}), 0
		l.Handle("novel", Runner{
			Run: func(ctx context.Context, h *Handle) (any, error) {
				res := c.runs[n]
				n++
				started <- struct{}{}
				<-end
				return res, nil
			},
			Join: func(a, b any) any { return a.(int) + b.(int) },
		})
		l.Start()
		j := Job{Media: "novel", Kind: Download, Slug: "a", Site: "x"}
		l.Add(j, true)
		for i := range c.runs {
			<-started
			if i < len(c.runs)-1 {
				l.Add(j, true)
			}
			end <- struct{}{}
		}
		until(t, func() bool { return len(l.Snapshot().Jobs) == 0 }, func() string { return c.name + ": it didn't end" })
		done := l.Snapshot().Finished
		switch {
		case c.want == nil && len(done) != 0:
			t.Errorf("%s: %+v", c.name, done)
		case c.want != nil && (len(done) != 1 || done[0].Data != c.want):
			t.Errorf("%s: finished %+v, want one with %v", c.name, done, c.want)
		}
		l.Stop()
	}
}
