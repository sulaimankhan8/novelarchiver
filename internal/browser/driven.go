package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/fetch"
)

// Driver is the small set of primitives a platform browser must provide
// (the Android WebView implements it in Java). All methods may block; the
// platform marshals onto its UI thread. Results are JSON strings so the
// interface stays gomobile-friendly.
type Driver interface {
	// Load navigates and blocks until the page has loaded.
	// Returns {"url": "...", "title": "..."}.
	Load(url string) (string, error)
	// Current returns {"url","title"} of the page now shown.
	Current() string
	// Fetch runs fetch(url) inside the current page.
	// Returns {"status": 200, "url": "...", "body": "..."}; status -1 on a
	// network/CORS error.
	Fetch(url string) (string, error)
	// Capture returns {"url","body"} with the rendered document HTML.
	Capture() (string, error)
	// Show makes the browser visible (true) or hides it (false).
	Show(visible bool)
	// Visible reports whether the user can see the browser now.
	Visible() bool
}

// Driven implements the same fetch strategy as the Windows window on top of
// a platform Driver.
type Driven struct {
	d    Driver
	opts Options

	turns turns
	navMu sync.RWMutex
	sem   chan struct{}
	gapMu sync.Mutex
	next  time.Time
}

// NewDriven wraps a platform driver.
func NewDriven(d Driver, opts Options) *Driven {
	return &Driven{d: d, opts: opts, sem: make(chan struct{}, 3)}
}

type pageInfo struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Status      int    `json:"status"`
	Body        string `json:"body"`
	ContentType string `json:"contentType"`
	B64         bool   `json:"b64"`
	// Ready is document.readyState at capture ("loading", "interactive",
	// "complete"); empty from older shells.
	Ready string `json:"ready"`
}

func decode(s string) pageInfo {
	var p pageInfo
	_ = json.Unmarshal([]byte(s), &p)
	return p
}

// Show opens the browser at url so the user can deal with a check or login.
func (b *Driven) Show(url string) error {
	if url != "" {
		go func() { _, _ = b.d.Load(url) }()
	}
	b.d.Show(true)
	return nil
}

// Close hides the browser.
func (b *Driven) Close() { b.d.Show(false) }

func (b *Driven) polite(ctx context.Context) error {
	b.gapMu.Lock()
	at := b.next
	if now := time.Now(); at.Before(now) {
		at = now
	}
	b.next = at.Add(400 * time.Millisecond)
	b.gapMu.Unlock()
	select {
	case <-time.After(time.Until(at)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Get implements fetch.Fetcher.
func (b *Driven) Get(ctx context.Context, rawURL, referer string) (*fetch.Page, error) {
	p, err := b.get(ctx, rawURL, referer)
	if err == nil {
		fetch.Alive(ctx)
	}
	return p, err
}

func (b *Driven) get(ctx context.Context, rawURL, referer string) (*fetch.Page, error) {
	if err := b.polite(ctx); err != nil {
		return nil, err
	}
	target := origin(rawURL)
	base := target
	isAPI := referer != "" && (origin(referer) != target || isAsset(rawURL))
	if isAPI {
		base = origin(referer)
	}
	done, err := b.turns.take(ctx, base, false)
	if err != nil {
		return nil, err
	}
	defer done()
	cur := decode(b.d.Current())
	if origin(cur.URL) != base || isChallenge(cur.Title) {
		start := rawURL
		if isAPI {
			start = referer
		}
		b.navMu.Lock()
		page, err := b.navigate(ctx, start, !isAPI, false)
		b.navMu.Unlock()
		if err != nil {
			return nil, err
		}
		if !isAPI {
			return page, nil
		}
	}
	page, err := b.inPageFetch(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if !isAPI && (looksBlocked(page.Status, string(page.Body)) || looksLikeLoader(string(page.Body))) {
		b.navMu.Lock()
		defer b.navMu.Unlock()
		return b.navigate(ctx, rawURL, true, false)
	}
	if page.Status >= 400 {
		return nil, &fetch.HTTPError{Status: page.Status, URL: rawURL}
	}
	return page, nil
}

func (b *Driven) inPageFetch(ctx context.Context, rawURL string) (*fetch.Page, error) {
	b.navMu.RLock()
	defer b.navMu.RUnlock()
	select {
	case b.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-b.sem }()
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt) * 1500 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		raw, err := b.d.Fetch(rawURL)
		if err = windowErr(err); err == fetch.ErrNoWindow {
			return nil, err // no point trying again until the screen is back
		} else if err != nil {
			lastErr = err
			continue
		}
		p := decode(raw)
		if p.Status < 0 {
			lastErr = fmt.Errorf("browser fetch failed for %s: %s", rawURL, p.Body)
			continue
		}
		return pageFromResult(p.Status, p.URL, p.Body, p.ContentType, p.B64)
	}
	return nil, lastErr
}

// Verify opens the window at url so the person can complete the site's
// check, and waits, however long it takes, until the site lets the app in.
// It returns ErrClosed if they close the window first.
func (b *Driven) Verify(ctx context.Context, url string) error {
	done, err := b.turns.take(ctx, origin(url), true)
	if err != nil {
		return err
	}
	defer done()
	b.navMu.Lock()
	defer b.navMu.Unlock()
	b.d.Show(true)
	defer b.d.Show(false)
	_, err = b.navigate(ctx, url, false, true)
	return err
}

// navigate loads a page and waits out loaders. A page only counts as loaded
// when neither its title nor its content is a human check. A check that
// doesn't go away by itself is a *fetch.CheckError, unless the person is
// here to complete it (verify).
func (b *Driven) navigate(ctx context.Context, rawURL string, wantHTML, verify bool) (*fetch.Page, error) {
	raw, err := b.d.Load(rawURL)
	if err != nil {
		return nil, windowErr(err)
	}
	info := decode(raw)
	start := time.Now()
	deadline := start.Add(45 * time.Second) // same as the shell's own page-load limit
	challenged, seen := false, false
	challenge := func() {
		if !challenged {
			challenged = true
			deadline = time.Now().Add(checkGrace)
		}
	}
	for {
		switch {
		case isChallenge(info.Title):
			challenge()
		case isInterstitial(info.Title):
			// loader page that moves on by itself
		default:
			if raw, err := b.d.Capture(); err == nil {
				p := decode(raw)
				// "loading" means the HTML is still arriving; reading it now
				// would cut the page short (e.g. half a chapter list).
				loading := p.Ready == "loading"
				if challengeBody(p.Body) {
					challenge()
				} else if p.Body != "" && !loading {
					if challenged {
						time.Sleep(1500 * time.Millisecond) // let the real page finish after the check
						if raw2, err := b.d.Capture(); err == nil {
							if p2 := decode(raw2); p2.Body != "" && p2.Ready != "loading" && !challengeBody(p2.Body) {
								p = p2
							}
						}
					}
					if !wantHTML {
						return &fetch.Page{URL: p.URL, Status: 200}, nil
					}
					return &fetch.Page{URL: p.URL, Status: 200, Body: []byte(p.Body)}, nil
				}
			}
		}
		if verify {
			// Showing it takes a moment, so it counts as closed only after
			// it has been seen open (or never opened at all).
			if b.d.Visible() {
				seen = true
			} else if seen || time.Since(start) > 10*time.Second {
				return nil, ErrClosed
			}
		} else if time.Now().After(deadline) {
			if challenged {
				return nil, &fetch.CheckError{URL: rawURL}
			}
			return nil, fmt.Errorf("page took too long to load: %s", rawURL)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		info = decode(b.d.Current())
	}
}

// NoWindow is what the phone's site window answers when the app's screen is
// closed (CoreHost.java says the same).
const NoWindow = "Open InkShelfs to continue."

// windowErr turns the window's "the app's screen is closed" answer into
// fetch.ErrNoWindow, so downloads wait for it instead of failing chapters.
func windowErr(err error) error {
	if err != nil && strings.Contains(err.Error(), NoWindow) {
		return fetch.ErrNoWindow
	}
	return err
}
