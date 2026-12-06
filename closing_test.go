package main

import (
	"testing"
	"time"
)

// The window can always be closed: if the page doesn't ask in time, Windows
// does.
func TestClosingShown(t *testing.T) {
	c := closing{asking: make(chan struct{}, 1)}
	a := &App{closing: &c}
	if !c.shown(a.ClosingShown, time.Second) {
		t.Error("the page asked, but it wasn't noticed")
	}
	if c.shown(func() {}, 10*time.Millisecond) {
		t.Error("nothing was asked, but it counted")
	}
	// One that came too late last time doesn't count this time.
	a.ClosingShown()
	a.ClosingShown()
	if c.shown(func() {}, 10*time.Millisecond) {
		t.Error("an old answer counted")
	}
	if !c.shown(func() { go func() { time.Sleep(20 * time.Millisecond); a.ClosingShown() }() }, time.Second) {
		t.Error("a slower page wasn't waited for")
	}
}

func TestCloseAppIsRemembered(t *testing.T) {
	a := &App{closing: newClosing()}
	if a.closing.can.Load() || a.closing.yes.Load() {
		t.Error("it starts as if the page had asked")
	}
	a.AskBeforeClosing()
	a.CloseApp() // with no window yet, it's only remembered
	if !a.closing.can.Load() || !a.closing.yes.Load() || a.beforeClose(nil) {
		t.Error("Pause and close should close it without asking again")
	}
}

// Closing again while it's being asked about doesn't ask again. Once it has
// been answered, it does.
func TestClosingOneQuestionAtATime(t *testing.T) {
	c := newClosing()
	answer, started := make(chan struct{}), make(chan struct{}, 10)
	ask := func() { started <- struct{}{}; <-answer }
	c.once(ask)
	<-started
	for i := 0; i < 5; i++ {
		c.once(ask)
	}
	time.Sleep(50 * time.Millisecond)
	if n := len(started); n != 0 {
		t.Errorf("%d more questions while one was open", n)
	}
	answer <- struct{}{}
	for end := time.Now().Add(2 * time.Second); c.one.Load() && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	c.once(ask)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Error("it didn't ask the next time")
	}
	close(answer)
}
