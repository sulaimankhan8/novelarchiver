package jobs

import (
	"encoding/json"
	"time"

	"novelarchiver/internal/library"
)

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
