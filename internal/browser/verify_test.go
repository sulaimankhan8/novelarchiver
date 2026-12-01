package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"novelarchiver/internal/fetch"
)

// fakeDriver is a site window on a pretend web where some sites show a
// human check until they're let through.
type fakeDriver struct {
	mu      sync.Mutex
	url     string
	checks  map[string]bool // origins that want a check
	visible bool
	shows   int
	wrong   int // fetches made while the window was on another site
	fetches int
}

func (d *fakeDriver) page() (title, body string) {
	if d.checks[origin(d.url)] {
		return "Just a moment...", `<html><head><title>Just a moment...</title></head></html>`
	}
	return "A story", "<html><body>" + strings.Repeat("story ", 50) + "</body></html>"
}

func (d *fakeDriver) Load(u string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.url = u
	title, _ := d.page()
	return fmt.Sprintf(`{"url":%q,"title":%q}`, u, title), nil
}

func (d *fakeDriver) Current() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	title, _ := d.page()
	return fmt.Sprintf(`{"url":%q,"title":%q}`, d.url, title)
}

func (d *fakeDriver) Fetch(u string) (string, error) {
	on := func() bool { d.mu.Lock(); defer d.mu.Unlock(); return origin(d.url) == origin(u) }
	ok := on()
	time.Sleep(3 * time.Millisecond)
	ok = ok && on()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fetches++
	if !ok {
		d.wrong++
	}
	return fmt.Sprintf(`{"status":200,"url":%q,"body":%q,"contentType":"text/html"}`, u, "<html><body>"+strings.Repeat("text ", 60)+"</body></html>"), nil
}

func (d *fakeDriver) Capture() (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, body := d.page()
	return fmt.Sprintf(`{"url":%q,"body":%q,"ready":"complete"}`, d.url, body), nil
}

func (d *fakeDriver) Show(v bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.visible = v
	if v {
		d.shows++
	}
}

func (d *fakeDriver) Visible() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.visible }

func (d *fakeDriver) set(f func()) { d.mu.Lock(); f(); d.mu.Unlock() }

// A check is reported without opening the window; Verify opens it and waits
// for the person, and ends if they close it.
func TestCheckWaitsForThePerson(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the time a check gets to pass by itself")
	}
	d := &fakeDriver{checks: map[string]bool{"https://a.test": true}}
	b := NewDriven(d, Options{})
	ctx := context.Background()

	_, err := b.Get(ctx, "https://a.test/1", "")
	var check *fetch.CheckError
	if !errors.As(err, &check) || check.URL != "https://a.test/1" {
		t.Fatalf("err = %v, want a check at /1", err)
	}
	if d.shows != 0 {
		t.Error("the window must not open by itself")
	}

	// Closed without completing it.
	res := make(chan error, 1)
	go func() { res <- b.Verify(ctx, check.URL) }()
	time.Sleep(1500 * time.Millisecond)
	if !d.Visible() {
		t.Error("Verify should open the window")
	}
	d.set(func() { d.visible = false })
	if err := <-res; !errors.Is(err, ErrClosed) {
		t.Errorf("closing it: err = %v", err)
	}

	// Completed. Meanwhile, nothing else moves the window away.
	go func() { res <- b.Verify(ctx, check.URL) }()
	time.Sleep(200 * time.Millisecond)
	other := make(chan error, 1)
	go func() { _, err := b.Get(ctx, "https://b.test/1", ""); other <- err }()
	select {
	case <-other:
		t.Error("another site used the window during the check")
	case <-time.After(1500 * time.Millisecond):
	}
	d.set(func() { d.checks["https://a.test"] = false })
	if err := <-res; err != nil {
		t.Errorf("after the check: %v", err)
	}
	if d.Visible() {
		t.Error("the window should close by itself")
	}
	if err := <-other; err != nil {
		t.Errorf("the other site should get its turn: %v", err)
	}
	if _, err := b.Get(ctx, "https://a.test/2", ""); err != nil {
		t.Errorf("the site should work now: %v", err)
	}
}

// Two sites reading through the one window take turns, and no request is
// ever made from the other site's page.
func TestSitesShareTheWindow(t *testing.T) {
	d := &fakeDriver{checks: map[string]bool{}}
	b := NewDriven(d, Options{})
	var wg sync.WaitGroup
	for _, site := range []string{"https://a.test", "https://b.test"} {
		for w := 0; w < 2; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 2; i++ {
					page, err := b.Get(context.Background(), fmt.Sprintf("%s/%d/%d", site, w, i), "")
					if err != nil || !strings.HasPrefix(page.URL, site) {
						t.Errorf("%s: %v %v", site, page, err)
					}
				}
			}()
		}
	}
	wg.Wait()
	if d.wrong > 0 {
		t.Errorf("%d of %d requests were made from another site's page", d.wrong, d.fetches)
	}
}

func TestTurns(t *testing.T) {
	var tt turns
	ctx := context.Background()
	a1, _ := tt.take(ctx, "a", false)
	a2, _ := tt.take(ctx, "a", false) // same site: together

	got := make(chan string, 3)
	var doneB func()
	ready := make(chan struct{})
	go func() { doneB, _ = tt.take(ctx, "b", false); got <- "b"; close(ready) }()
	time.Sleep(20 * time.Millisecond)

	// Someone who gives up waiting leaves the line.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	if _, err := tt.take(short, "c", true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	cancel()

	a1()
	a1() // releasing twice counts once
	select {
	case <-got:
		t.Fatal("b started while a was still using the window")
	case <-time.After(20 * time.Millisecond):
	}
	a2()
	<-ready
	tt.mu.Lock()
	tt.since = time.Now().Add(-time.Minute) // b has had the window for long
	tt.mu.Unlock()
	go func() { f, _ := tt.take(ctx, "a", false); got <- "a"; f() }()
	time.Sleep(20 * time.Millisecond)
	go func() { f, _ := tt.take(ctx, "b", false); got <- "b again"; f() }()
	time.Sleep(20 * time.Millisecond)
	doneB()
	if x, y, z := <-got, <-got, <-got; x != "b" || y != "a" || z != "b again" {
		t.Errorf("order: %s, %s, %s; a was waiting, so b shouldn't keep the window", x, y, z)
	}
}
