package browser

import (
	"context"
	"sync"
	"time"
)

// turns shares the one site window between sites. The window can only be on
// one site at a time, so requests for the same site run together, and the
// next site gets its turn when they finish. A site others are waiting for
// takes no new requests after maxTurn.
type turns struct {
	mu      sync.Mutex
	site    string
	n       int // requests using the window now
	alone   bool
	since   time.Time
	waiting []*turn
}

type turn struct {
	site  string
	alone bool
	ready chan struct{}
}

const maxTurn = 4 * time.Second

// take waits for the window to be free for site. alone keeps every other
// request out, even for the same site (someone is using the window). Call
// the function it returns when done.
func (t *turns) take(ctx context.Context, site string, alone bool) (func(), error) {
	t.mu.Lock()
	switch {
	case t.n == 0 && len(t.waiting) == 0:
		t.site, t.alone, t.since = site, alone, time.Now()
		t.n = 1
		t.mu.Unlock()
		return t.release(), nil
	case t.n > 0 && t.site == site && !t.alone && !alone && (len(t.waiting) == 0 || time.Since(t.since) < maxTurn):
		t.n++
		t.mu.Unlock()
		return t.release(), nil
	}
	me := &turn{site, alone, make(chan struct{})}
	t.waiting = append(t.waiting, me)
	t.mu.Unlock()
	select {
	case <-me.ready:
		return t.release(), nil
	case <-ctx.Done():
	}
	t.mu.Lock()
	for i, w := range t.waiting {
		if w == me {
			t.waiting = append(t.waiting[:i:i], t.waiting[i+1:]...)
			t.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	t.mu.Unlock()
	t.release()() // its turn came at the same moment
	return nil, ctx.Err()
}

func (t *turns) release() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if t.n--; t.n > 0 || len(t.waiting) == 0 {
				return
			}
			first := t.waiting[0]
			t.site, t.alone, t.since = first.site, first.alone, time.Now()
			rest := t.waiting[:0:0]
			for i, w := range t.waiting {
				if i == 0 || !first.alone && !w.alone && w.site == first.site {
					t.n++
					close(w.ready)
				} else {
					rest = append(rest, w)
				}
			}
			t.waiting = rest
		})
	}
}
