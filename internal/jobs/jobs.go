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
	"errors"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/library"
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
	case errors.As(err, &check):
		j.State, j.CheckURL = Needs, check.URL
	case fetch.IsDiskFull(err):
		l.pauseAll(Storage)
		j.State, j.Why, j.Together = Paused, Storage, true
	case errors.Is(err, fetch.ErrOffline):
		j.State, j.Why = Waiting, Offline
		l.waitForInternet(j.ID)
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

// ---- telling and saving

// tell reports the list: straight away when it changed, and for progress at
// most 4 times a second (the last change is always reported).
func (l *List) tell(now bool) {
	if l.OnChange == nil {
		return
	}
	l.mu.Lock()
	if gap := time.Since(l.told); !now && gap < 250*time.Millisecond {
		if !l.tellSoon {
			l.tellSoon = true
			time.AfterFunc(250*time.Millisecond-gap, func() {
				l.mu.Lock()
				l.tellSoon = false
				l.mu.Unlock()
				l.tell(true)
			})
		}
		l.mu.Unlock()
		return
	}
	l.told = time.Now()
	s := l.snapshot()
	l.mu.Unlock()
	l.OnChange(s)
}

func (l *List) save() {
	l.mu.Lock()
	s := saved{NextID: l.nextID, Finished: l.finished}
	for _, j := range l.jobs {
		c := *j
		c.Message, c.Done, c.Total, c.Failed, c.Progress = "", 0, 0, 0, nil
		s.Jobs = append(s.Jobs, &c)
	}
	l.listSeq++
	seq := l.listSeq
	data, err := json.Marshal(s)
	l.mu.Unlock()
	if err != nil || l.path == "" {
		return
	}
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	if seq < l.saveSeq {
		return // a newer list is already saved
	}
	if library.ReplaceFile(l.path, data) == nil {
		l.saveSeq = seq
	}
}
