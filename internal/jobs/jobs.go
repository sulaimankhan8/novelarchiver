// Package jobs is the one list of work for novels and manga: what runs,
// in which order, and what is paused, stuck or finished. The list is saved,
// so it survives the app being closed.
//
// What a job still has to do isn't kept here. It's on the chapters
// themselves (they're marked as waiting), so a job can always be stopped
// and carried on.
package jobs

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Kinds of job, in the order they run.
const (
	Open     = "open"     // one chapter someone is waiting to read
	Check    = "check"    // look for new chapters
	Download = "download" // save the chapters that are waiting
	Edits    = "edits"    // compare saved chapters with the site
)

// States of a job.
const (
	Waiting = "waiting"
	Running = "running"
	Paused  = "paused"
	Needs   = "needs"   // the site wants the person to verify
	Problem = "problem" // it failed; it can be tried again
)

// Why a job is paused, or is waiting for more than its turn.
const (
	ByYou   = "you"
	Storage = "storage"  // paused: storage is full
	Limit   = "limit"    // paused: Android's daily background limit
	Copied  = "restored" // paused: it came from a backup
	WiFi    = "wifi"     // waiting for Wi-Fi
	Offline = "offline"  // waiting for internet
	Window  = "window"   // waiting for the app's screen (the site window)
	// Running, but nothing has come back for a while: "No response, still
	// trying". After longer it stops and waits, as Unreachable.
	Stalled     = "stalled"
	Unreachable = "unreachable" // waiting: nothing came back, tried again soon
)

const (
	maxRunning  = 3 // jobs reading sites at once
	keepResults = 20
	resultAge   = 7 * 24 * time.Hour
)

// Job is one entry in the list.
type Job struct {
	ID    int    `json:"id"`
	Media string `json:"media"` // "novel" or "manga"
	Kind  string `json:"kind"`
	Slug  string `json:"slug,omitempty"` // "" until a pasted link is in the library
	Site  string `json:"site,omitempty"` // site ID; jobs on one site take turns
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	Cover string `json:"cover,omitempty"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	Error string `json:"error,omitempty"`
	// CheckURL is the page that wants the person to verify (Needs).
	CheckURL string `json:"checkUrl,omitempty"`
	// Auto jobs weren't started by the person.
	Auto bool `json:"auto,omitempty"`
	// Mobile lets this one job use mobile data.
	Mobile bool `json:"mobile,omitempty"`
	// Together marks the jobs "Pause all" paused, for "Resume all".
	Together bool `json:"together,omitempty"`
	// Args is the rest of what the runner needs to know.
	Args  json.RawMessage `json:"args,omitempty"`
	Added time.Time       `json:"added"`

	// How it's going. Not saved.
	Message  string `json:"message,omitempty"`
	Done     int    `json:"done,omitempty"`
	Total    int    `json:"total,omitempty"`
	Failed   int    `json:"failed,omitempty"`
	Progress any    `json:"progress,omitempty"`
}

func (j *Job) quick() bool { return j.Kind == Open || j.Kind == Check }

// Into decodes Args.
func (j Job) Into(v any) error {
	if len(j.Args) == 0 {
		return nil
	}
	return json.Unmarshal(j.Args, v)
}

// Encode makes Args from v.
func Encode(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return data
}

// Result is a finished job.
type Result struct {
	Job
	At   time.Time `json:"at"`
	Data any       `json:"data,omitempty"`
}

// Snapshot is the list as the UI shows it.
type Snapshot struct {
	Jobs     []Job    `json:"jobs"`
	Finished []Result `json:"finished"`
}

// Runner does the jobs of one media.
type Runner struct {
	// Run does a job. When ctx ends it stops, leaving what's left waiting.
	// The value it returns goes in the job's Result (nil: not worth one).
	Run func(ctx context.Context, h *Handle) (any, error)
	// Join makes one result of two, when a job was asked for again while it
	// ran and so ran twice (nil: the later one is kept). Neither is nil.
	Join func(earlier, later any) any
	// Forget is called before a job is cancelled: nothing it was going to
	// do may wait any longer. It isn't called for a job that finished.
	Forget func(j Job)
	// Explain turns an error into words for a person.
	Explain func(err error) string
}

type running struct {
	job    *Job
	cancel context.CancelFunc
	// stop is what to do with the job once it has stopped: a state (Paused
	// or Waiting), "cancel", or "" if it ended by itself.
	stop  string
	why   string
	again bool // asked for again while it ran
	seq   int  // start order
	done  chan struct{}
	moved atomic.Int64 // when it last got anywhere (UnixNano): a page arrived, or Handle.Set
}

// List is the list of jobs. Create it with New, add the runners, then call
// Start.
type List struct {
	// MayDownload reports whether downloads may use this connection (nil:
	// always). Online reports whether there is one (nil: don't know).
	MayDownload func() bool
	Online      func() bool
	// OnChange is told about every change, at most a few times a second
	// for progress.
	OnChange func(Snapshot)

	path    string
	runners map[string]Runner

	mu       sync.Mutex
	jobs     []*Job
	finished []Result
	run      map[int]*running
	retryAt  map[int]time.Time // jobs waiting for internet
	part     map[int]any       // what a job that's running again returned before
	nextID   int
	seq      int
	started  bool
	stopped  bool
	held     int           // Hold calls not released yet
	changed  chan struct{} // closed and replaced on every change
	told     time.Time
	tellSoon bool
	wg       sync.WaitGroup

	saveMu  sync.Mutex
	saveSeq int // of the newest list written
	listSeq int // of the newest list made
}

type saved struct {
	NextID   int      `json:"nextId"`
	Jobs     []*Job   `json:"jobs"`
	Finished []Result `json:"finished"`
}

// New reads the saved list. Nothing runs until Start.
func New(path string) *List {
	l := &List{path: path, runners: map[string]Runner{}, run: map[int]*running{}, retryAt: map[int]time.Time{}, part: map[int]any{},
		nextID: 1, changed: make(chan struct{})}
	data, err := os.ReadFile(path)
	if err != nil {
		return l
	}
	var s saved
	if json.Unmarshal(data, &s) != nil {
		// Damaged: start empty, but keep it. The chapters still know
		// they're waiting, so their jobs are made again.
		_ = os.Rename(path, path+".damaged")
		return l
	}
	l.nextID = max(s.NextID, 1)
	for _, j := range s.Jobs {
		if j == nil || j.ID <= 0 || j.Auto && j.Kind == Check {
			continue // a check at app start: it's time for another one
		}
		l.nextID = max(l.nextID, j.ID+1)
		switch {
		case j.State == Running, j.State == Paused && j.Why == Limit:
			j.State, j.Why = Waiting, ""
		case j.State == Waiting:
			j.Why = ""
		}
		l.jobs = append(l.jobs, j)
	}
	l.finished = s.Finished
	for _, r := range l.finished {
		l.nextID = max(l.nextID, r.ID+1)
	}
	l.trimFinished()
	return l
}

// Handle adds the runner for a media. Call it before Start.
func (l *List) Handle(media string, r Runner) { l.runners[media] = r }

// Start lets jobs run.
func (l *List) Start() {
	l.mu.Lock()
	l.started = true
	l.mu.Unlock()
	l.update(true)
}

// Stop stops every job and waits for them, up to a few seconds. Jobs that
// were running carry on the next time the app starts.
func (l *List) Stop() {
	l.mu.Lock()
	l.stopped = true
	for _, r := range l.run {
		if r.stop == "" {
			r.stop = Waiting
		}
		r.cancel()
	}
	l.mu.Unlock()
	l.update(true)
	done := make(chan struct{})
	go func() { l.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
	}
	l.save()
}

// Hold stops every running job and waits for them, and lets nothing run
// until the function it returns is called. Then they carry on.
func (l *List) Hold() func() {
	l.mu.Lock()
	l.held++
	var running []*running
	for _, r := range l.run {
		if r.stop == "" {
			r.stop = Waiting
		}
		r.cancel()
		running = append(running, r)
	}
	l.mu.Unlock()
	for _, r := range running {
		<-r.done
	}
	l.update(true)
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.held--
			l.mu.Unlock()
			l.update(true)
		})
	}
}

// Snapshot returns the list as it is now.
func (l *List) Snapshot() Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.snapshot()
}

func (l *List) snapshot() Snapshot {
	s := Snapshot{Jobs: make([]Job, 0, len(l.jobs)), Finished: append([]Result{}, l.finished...)}
	for _, j := range l.jobs {
		s.Jobs = append(s.Jobs, *j)
	}
	return s
}

// find returns the job with this ID. Callers hold l.mu.
func (l *List) find(id int) *Job {
	for _, j := range l.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (l *List) remove(id int) {
	for i, j := range l.jobs {
		if j.ID == id {
			l.jobs = append(l.jobs[:i:i], l.jobs[i+1:]...)
			break
		}
	}
	delete(l.retryAt, id)
	delete(l.part, id)
}

// same reports whether a and b are the same piece of work.
func same(a, b *Job) bool {
	if a.Media != b.Media || a.Kind != b.Kind {
		return false
	}
	if a.Slug != "" && b.Slug != "" {
		return a.Slug == b.Slug && (a.Kind != Open || string(a.Args) == string(b.Args))
	}
	return a.URL != "" && linkKey(a.URL) == linkKey(b.URL)
}

func linkKey(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(u)), "https://"), "http://")
	return strings.TrimRight(strings.TrimPrefix(u, "www."), "/")
}

// Added says what Add did with a job.
type Added struct {
	ID int `json:"id"`
	// Status is "started", "queued", or for a job that was already in the
	// list its state ("running", "paused"…).
	Status string `json:"status"`
}

// Add puts a job in the list. If the same one is already there, that one
// does the work instead: if it's running it looks for more to do before it
// ends, and if it failed it's tried again. A paused one stays paused,
// unless resume is set (the person just asked for this).
func (l *List) Add(j Job, resume bool) Added {
	l.mu.Lock()
	for _, have := range l.jobs {
		if !same(have, &j) {
			continue
		}
		a := Added{have.ID, have.State}
		r := l.run[have.ID]
		switch {
		case r != nil && r.stop == "":
			r.again = true
		case r != nil && resume && r.stop != "cancel":
			r.stop, r.why, a.Status = Waiting, "", Waiting // it was just being paused
		case r != nil && r.stop == "cancel":
			continue // that one is on its way out
		case have.State == Problem, have.State == Paused && resume:
			l.release(have)
			a.Status = "queued"
		case have.State == Waiting:
			a.Status = "queued"
		}
		if resume {
			have.Auto = false
		}
		l.mu.Unlock()
		l.update(true)
		return a
	}
	j.ID, j.State, j.Added = l.nextID, Waiting, time.Now()
	l.nextID++
	l.jobs = append(l.jobs, &j)
	id := j.ID
	l.mu.Unlock()
	l.update(true)

	l.mu.Lock()
	defer l.mu.Unlock()
	if have := l.find(id); have != nil && have.State != Running {
		return Added{id, "queued"}
	}
	return Added{id, "started"}
}

// Restore adds jobs from a backup, paused. Jobs already here win.
func (l *List) Restore(jobs []Job) {
	l.mu.Lock()
	for _, j := range jobs {
		dup := false
		for _, have := range l.jobs {
			dup = dup || same(have, &j)
		}
		if dup || j.quick() {
			continue
		}
		j.ID, j.State, j.Why, j.Error, j.CheckURL, j.Together = l.nextID, Paused, Copied, "", "", false
		l.nextID++
		l.jobs = append(l.jobs, &j)
	}
	l.mu.Unlock()
	l.update(true)
}

// release lets a job run again. Callers hold l.mu.
func (l *List) release(j *Job) {
	j.State, j.Why, j.Error, j.CheckURL, j.Together = Waiting, "", "", "", false
	delete(l.retryAt, j.ID)
}

// Pause stops a job until it's resumed.
func (l *List) Pause(id int) {
	l.mu.Lock()
	if j := l.find(id); j != nil {
		l.pause(j, ByYou)
	}
	l.mu.Unlock()
	l.update(true)
}

func (l *List) pause(j *Job, why string) bool {
	if r := l.run[j.ID]; r != nil {
		if r.stop == "cancel" || r.stop == Paused {
			return false
		}
		r.stop, r.why = Paused, why
		r.cancel()
	} else if j.State != Waiting {
		return false
	}
	j.State, j.Why = Paused, why
	delete(l.retryAt, j.ID)
	return true
}

// PauseAll pauses everything that is running or waiting. ResumeAll with
// together set resumes just those jobs; without it, every paused job.
func (l *List) PauseAll(why string) {
	l.mu.Lock()
	l.pauseAll(why)
	l.mu.Unlock()
	l.update(true)
}

func (l *List) pauseAll(why string) {
	for _, j := range l.jobs {
		j.Together = l.pause(j, why) || j.Together && j.State == Paused
	}
}

// ResumeAll resumes paused jobs (see PauseAll).
func (l *List) ResumeAll(together bool) {
	l.mu.Lock()
	for _, j := range l.jobs {
		if j.State == Paused && (!together || j.Together) {
			l.resume(j)
		}
	}
	l.mu.Unlock()
	l.update(true)
}

// Resume lets a paused job continue, or tries one that failed again.
func (l *List) Resume(id int) {
	l.mu.Lock()
	if j := l.find(id); j != nil && (j.State == Paused || j.State == Problem || j.State == Needs) {
		l.resume(j)
	}
	l.mu.Unlock()
	l.update(true)
}

func (l *List) resume(j *Job) {
	if r := l.run[j.ID]; r != nil { // still stopping
		if r.stop == "cancel" {
			return
		}
		r.stop, r.why = Waiting, ""
	}
	l.release(j)
}

// Verified lets every job that needed a check at this site carry on.
func (l *List) Verified(u string) {
	host := hostOf(u)
	l.mu.Lock()
	for _, j := range l.jobs {
		if j.State == Needs && hostOf(j.CheckURL) == host {
			l.release(j)
		}
	}
	l.mu.Unlock()
	l.update(true)
}

// WindowBack lets every job that was waiting for the site window (the
// app's screen on a phone) carry on from where it stopped.
func (l *List) WindowBack() {
	l.mu.Lock()
	for _, j := range l.jobs {
		if j.State == Waiting && j.Why == Window {
			l.release(j)
		}
	}
	l.mu.Unlock()
	l.update(true)
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return strings.TrimPrefix(strings.ToLower(p.Host), "www.")
}

// UseMobile lets one job use mobile data.
func (l *List) UseMobile(id int) {
	l.mu.Lock()
	if j := l.find(id); j != nil {
		j.Mobile = true
	}
	l.mu.Unlock()
	l.update(true)
}

// Cancel stops a job and takes it off the list. What it saved is kept, and
// the rest no longer waits.
func (l *List) Cancel(id int) {
	l.mu.Lock()
	j := l.find(id)
	if j == nil {
		l.mu.Unlock()
		return
	}
	r := l.run[id]
	if r != nil {
		r.stop = "cancel"
		r.cancel()
	}
	l.mu.Unlock()
	if r != nil {
		return // it's forgotten once it has stopped (see finish)
	}
	l.forget(j)
	l.mu.Lock()
	if l.run[id] == nil {
		l.remove(id)
	}
	l.mu.Unlock()
	l.update(true)
}

// CancelAll cancels every job.
func (l *List) CancelAll() {
	for _, j := range l.Snapshot().Jobs {
		l.Cancel(j.ID)
	}
}

// Drop stops a book's jobs, waits for them, and takes them off the list: it
// is being removed, or replaced.
func (l *List) Drop(media, slug string) {
	for _, j := range l.Snapshot().Jobs {
		if j.Media == media && j.Slug == slug {
			l.mu.Lock()
			r := l.run[j.ID]
			l.mu.Unlock()
			l.Cancel(j.ID)
			if r != nil {
				<-r.done
			}
		}
	}
	l.mu.Lock()
	keep := l.finished[:0:0]
	for _, f := range l.finished {
		if f.Media != media || f.Slug != slug {
			keep = append(keep, f)
		}
	}
	l.finished = keep
	l.mu.Unlock()
	l.update(true)
}

// forget runs the runner's Forget for a job.
func (l *List) forget(j *Job) {
	l.mu.Lock()
	job := *j
	l.mu.Unlock()
	if f := l.runners[job.Media].Forget; f != nil {
		f(job)
	}
}

// Move puts a waiting job by steps earlier (negative) or later among the
// waiting jobs of its kind.
func (l *List) Move(id, steps int) {
	l.mu.Lock()
	var at []int // indexes of waiting jobs like it
	pos := -1
	j := l.find(id)
	for i, o := range l.jobs {
		if j != nil && o.Kind == j.Kind && o.State == Waiting {
			if o == j {
				pos = len(at)
			}
			at = append(at, i)
		}
	}
	if pos >= 0 {
		to := max(0, min(len(at)-1, pos+steps))
		for pos != to {
			next := pos + 1
			if to < pos {
				next = pos - 1
			}
			l.jobs[at[pos]], l.jobs[at[next]] = l.jobs[at[next]], l.jobs[at[pos]]
			pos = next
		}
	}
	l.mu.Unlock()
	l.update(true)
}

// ClearFinished takes one finished job off the list, or all of them (0).
func (l *List) ClearFinished(id int) {
	l.mu.Lock()
	keep := l.finished[:0:0]
	for _, f := range l.finished {
		if id != 0 && f.ID != id {
			keep = append(keep, f)
		}
	}
	l.finished = keep
	l.mu.Unlock()
	l.update(true)
}

// Busy reports whether a job for this book is running.
func (l *List) Busy(media, slug string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.run {
		if r.job.Media == media && r.job.Slug == slug {
			return true
		}
	}
	return false
}

// Has reports whether the list has a job of this kind for a book.
func (l *List) Has(media, kind, slug string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, j := range l.jobs {
		if j.Media == media && j.Kind == kind && j.Slug == slug {
			return true
		}
	}
	return false
}

func (l *List) trimFinished() {
	keep := l.finished[:0:0]
	for _, r := range l.finished {
		if time.Since(r.At) < resultAge && len(keep) < keepResults {
			keep = append(keep, r)
		}
	}
	l.finished = keep
}
