package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"novelarchiver/internal/fetch"
)

// ---- running

// update starts what can start, wakes whatever is waiting for a turn, and
// tells everyone. save is set when the list itself changed.
func (l *List) update(save bool) {
	l.mu.Lock()
	l.schedule()
	close(l.changed)
	l.changed = make(chan struct{})
	l.mu.Unlock()
	if save {
		l.save()
	}
	l.tell(save)
}

// schedule starts every job that can start. Callers hold l.mu.
func (l *List) schedule() {
	if !l.started || l.stopped || l.held > 0 {
		return
	}
	order := append([]*Job{}, l.jobs...)
	rank := map[string]int{Open: 0, Check: 1, Download: 2, Edits: 3}
	sort.SliceStable(order, func(a, b int) bool { return rank[order[a].Kind] < rank[order[b].Kind] })
	for _, j := range order {
		if j.State != Waiting || l.run[j.ID] != nil || l.runners[j.Media].Run == nil || time.Now().Before(l.retryAt[j.ID]) {
			continue
		}
		n := 0
		var clash, lastEdits *running
		for _, r := range l.run {
			if r.job.quick() != j.quick() {
				continue // quick jobs don't wait for long ones (see Gate)
			}
			n++
			if r.job.Kind == Edits && (lastEdits == nil || r.seq > lastEdits.seq) {
				lastEdits = r
			}
			if r.job.Site != "" && r.job.Site == j.Site || r.job.Slug != "" && r.job.Media == j.Media && r.job.Slug == j.Slug {
				clash = r
			}
		}
		if clash == nil && n < maxRunning {
			l.start(j)
			continue
		}
		// A download never waits for a check for edits: that one stops,
		// and carries on later from the same chapter.
		if j.Kind == Download {
			if clash == nil {
				clash = lastEdits
			}
			if clash != nil && clash.job.Kind == Edits && clash.stop == "" {
				clash.stop = Waiting
				clash.cancel()
			}
		}
	}
}

func (l *List) start(j *Job) {
	ctx, cancel := context.WithCancel(context.Background())
	l.seq++
	r := &running{job: j, cancel: cancel, seq: l.seq, done: make(chan struct{})}
	r.moved.Store(time.Now().UnixNano())
	ctx = fetch.WithAlive(ctx, func() { r.moved.Store(time.Now().UnixNano()) })
	l.run[j.ID] = r
	j.State, j.Why, j.Error, j.Message = Running, "", "", ""
	j.Done, j.Total, j.Failed, j.Progress = 0, 0, 0, nil
	delete(l.retryAt, j.ID)
	runner := l.runners[j.Media]
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer close(r.done)
		defer cancel()
		data, err := l.safely(runner, ctx, &Handle{l: l, r: r})
		l.finish(r, runner, data, err)
	}()
	go l.watch(r)
}

// How long a running job may get nowhere before it says so (Stalled), before
// the connection is looked at, and before it stops and waits (Unreachable,
// tried again after unreachableRetry).
var (
	checkOnlineAfter = 6 * time.Second
	stalledAfter     = 15 * time.Second
	giveUpAfter      = 60 * time.Second
	unreachableRetry = 30 * time.Second
	watchEvery       = 2 * time.Second
)

// watch keeps a running job honest when the connection goes: it never says
// it's downloading while nothing comes back. Offline, it waits for the
// internet; with no answer for long, it stops and tries again later. Chapters
// it was getting stay waiting, not failed.
func (l *List) watch(r *running) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
		}
		l.mu.Lock()
		idle, busy := time.Since(time.Unix(0, r.moved.Load())), r.stop != ""
		l.mu.Unlock()
		if busy || idle < checkOnlineAfter {
			continue
		}
		offline := l.Online != nil && !l.Online()
		l.mu.Lock()
		j, changed := r.job, false
		switch {
		case r.stop != "":
		case offline:
			r.stop, r.why = Waiting, Offline
			j.State, j.Why = Waiting, Offline // says so now, while it winds down
			r.cancel()
			changed = true
		case idle >= giveUpAfter:
			r.stop, r.why = Waiting, Unreachable
			j.State, j.Why = Waiting, Unreachable
			r.cancel()
			changed = true
		case idle >= stalledAfter && j.Why != Stalled:
			j.Why = Stalled
			changed = true
		case idle < stalledAfter && j.Why == Stalled: // pages are arriving again
			j.Why = ""
			changed = true
		}
		l.mu.Unlock()
		if changed {
			l.tell(true)
		}
	}
}

// safely runs a job, turning a crash into an ordinary error so it can't
// take the rest of the app down.
func (l *List) safely(runner Runner, ctx context.Context, h *Handle) (data any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("something went wrong inside the app")
			if e, ok := p.(error); ok {
				err = errors.Join(err, e)
			}
		}
	}()
	return runner.Run(ctx, h)
}

func (l *List) finish(r *running, runner Runner, data any, err error) {
	j := r.job
	l.mu.Lock()
	stop := r.stop
	l.mu.Unlock()
	if stop == "cancel" && err != nil {
		l.forget(j)
	}

	l.mu.Lock()
	delete(l.run, j.ID)
	// The last of several runs may find nothing left to do. What the
	// earlier ones did is still this job's result.
	if earlier := l.part[j.ID]; err == nil && earlier != nil {
		switch {
		case data == nil:
			data = earlier
		case runner.Join != nil:
			data = runner.Join(earlier, data)
		}
	}
	var check *fetch.CheckError
	switch {
	case err == nil && r.again && r.stop == "":
		if data != nil {
			l.part[j.ID] = data
		}
		l.release(j) // asked for again while it ran: see if there's more
	case err == nil || r.stop == "cancel":
		l.remove(j.ID)
		if err == nil && data != nil {
			res := Result{Job: *j, At: time.Now(), Data: data}
			res.State, res.Why, res.Message, res.Progress, res.Args = "", "", "", nil, nil
			l.finished = append([]Result{res}, l.finished...)
			l.trimFinished()
		}
	case r.stop != "":
		j.State, j.Why = r.stop, r.why
		switch r.why {
		case Offline:
			l.waitForInternet(j.ID)
		case Unreachable:
			l.retryAt[j.ID] = time.Now().Add(unreachableRetry)
			time.AfterFunc(unreachableRetry, func() { l.update(false) })
		}
	case errors.As(err, &check):
		j.State, j.CheckURL = Needs, check.URL
	case fetch.IsDiskFull(err):
		l.pauseAll(Storage)
		j.State, j.Why, j.Together = Paused, Storage, true
	case errors.Is(err, fetch.ErrOffline):
		j.State, j.Why = Waiting, Offline
		l.waitForInternet(j.ID)
	case errors.Is(err, fetch.ErrNoWindow):
		// Carries on from the same chapter when the screen is back (WindowBack).
		j.State, j.Why = Waiting, Window
		l.retryAt[j.ID] = time.Now().Add(365 * 24 * time.Hour)
	default:
		j.State, j.Error = Problem, err.Error()
		if runner.Explain != nil {
			j.Error = runner.Explain(err)
		}
	}
	l.mu.Unlock()
	l.update(true)
}

// retryEvery is how often a missing connection is looked for again.
var retryEvery = 10 * time.Second

// waitForInternet tries a job again once there is a connection. Callers
// hold l.mu.
func (l *List) waitForInternet(id int) {
	l.retryAt[id] = time.Now().Add(365 * 24 * time.Hour)
	go func() {
		for {
			time.Sleep(retryEvery)
			l.mu.Lock()
			j := l.find(id)
			waiting := j != nil && j.State == Waiting && j.Why == Offline && l.run[id] == nil && !l.stopped
			l.mu.Unlock()
			if !waiting {
				return
			}
			if l.Online != nil && !l.Online() {
				continue
			}
			l.mu.Lock()
			if j.State == Waiting && j.Why == Offline {
				l.release(j)
			}
			l.mu.Unlock()
			l.update(true)
			return
		}
	}()
}

// Handle is a running job, as its runner sees it.
type Handle struct {
	l *List
	r *running
}

// Job is a copy of the job as it is now.
func (h *Handle) Job() Job {
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	return *h.r.job
}

// Set changes how the job shows (its title, progress…).
func (h *Handle) Set(f func(j *Job)) {
	h.l.mu.Lock()
	f(h.r.job)
	h.r.moved.Store(time.Now().UnixNano()) // it got somewhere
	if h.r.job.Why == Stalled {
		h.r.job.Why = ""
	}
	h.l.mu.Unlock()
	h.l.tell(false)
}

// Keep changes the job and saves it: what it needs to carry on later, or
// the book it turned out to be for.
func (h *Handle) Keep(f func(j *Job)) {
	h.l.mu.Lock()
	f(h.r.job)
	h.l.mu.Unlock()
	h.l.update(true)
}

// SetArgs replaces and saves Args.
func (h *Handle) SetArgs(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.l.mu.Lock()
	h.r.job.Args = data
	h.l.mu.Unlock()
	h.l.save()
}

// Gate waits for the job's turn. A job calls it before each chapter. Long
// jobs wait there while a quick one uses their site, while there are more
// than 3 jobs at work, and (unless told otherwise) for Wi-Fi.
func (h *Handle) Gate(ctx context.Context) error {
	l := h.l
	waited := false
	defer func() {
		if waited {
			h.Set(func(j *Job) {
				if j.State == Running {
					j.Why = ""
				}
			})
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.mu.Lock()
		j := h.r.job
		blocked, changed, mobile := l.mustWait(h.r), l.changed, j.Mobile
		l.mu.Unlock()
		wait := 5 * time.Second
		if !blocked {
			if j.quick() && j.Kind != Open || mobile || l.MayDownload == nil || l.MayDownload() {
				return nil
			}
			wait = 3 * time.Second
			if !waited {
				waited = true
				h.Set(func(j *Job) {
					if j.State == Running {
						j.Why = WiFi
					}
				})
			}
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-time.After(wait):
		}
	}
}

// mustWait reports whether a long job has to let others go first. Callers
// hold l.mu.
func (l *List) mustWait(r *running) bool {
	if r.job.quick() {
		return false
	}
	ahead := 0
	for _, o := range l.run {
		if o == r {
			continue
		}
		if o.job.quick() {
			if o.job.Site != "" && o.job.Site == r.job.Site {
				return true
			}
			ahead++
		} else if o.seq < r.seq {
			ahead++
		}
	}
	return ahead >= maxRunning
}
