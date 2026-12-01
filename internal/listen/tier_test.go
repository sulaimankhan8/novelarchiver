package listen

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"novelarchiver/internal/library"
	"novelarchiver/internal/tts"
)

func TestSpeedMeterAndTier(t *testing.T) {
	var m speedMeter
	if _, ok := m.add(time.Second, 5); ok {
		t.Error("judged speed from 5 s of audio")
	}
	m = speedMeter{}
	for i := 0; i < 30; i++ {
		m.add(900*time.Millisecond, 1) // 0.9 s of work per second of speech
	}
	r, ok := m.add(9*time.Second, 10)
	if !ok || r < 0.85 || r > 0.95 {
		t.Fatalf("rtf = %.2f %v", r, ok)
	}
	if tierFor(r) != "ahead" || tierFor(0.3) != "live" || tierFor(1.2) != "slow" {
		t.Error("tiers")
	}
}

// fiveChapters makes chapters 1-5, with 3 locked.
func fiveChapters(t *testing.T, st *library.Store) {
	t.Helper()
	b, _ := st.Load("demo")
	for n := 2; n <= 5; n++ {
		c := library.Chapter{Number: n, Title: "Chapter", State: library.StateOK}
		if n == 3 {
			c.State = library.StateLocked
		} else {
			_ = st.WriteChapter("demo", n, `<p>Chapter text, short and plain.</p>`)
		}
		b.Chapters = append(b.Chapters, c)
	}
	_ = st.Save(b)
}

func TestAheadWindowFollowsTier(t *testing.T) {
	st, r, eng := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	fiveChapters(t, st)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	if got := s.aheadList("demo", 1); len(got) != 1 || got[0] != 2 {
		t.Errorf("fast device: ahead = %v, want [2]", got)
	}
	// A phone that only just keeps up renders three ahead, skipping the
	// locked chapter.
	for i := 0; i < 5; i++ {
		s.meter.add(9*time.Second, 10)
	}
	if got := s.aheadList("demo", 1); len(got) != 3 || got[0] != 2 || got[1] != 4 || got[2] != 5 {
		t.Errorf("ahead device: ahead = %v, want [2 4 5]", got)
	}
	s.Want("demo", 1)
	waitFor(t, "chapters 2, 4 and 5 rendered ahead", func() bool {
		return s.status("demo", 5).State == "ready" && s.status("demo", 4).State == "ready" && s.status("demo", 2).State == "ready"
	})
	if st := s.Status("demo", 1); st.Tier != "ahead" || st.RTF < 0.8 {
		t.Errorf("status tier = %q rtf %.2f", st.Tier, st.RTF)
	}
}

// named is a test engine with its own name.
type named struct {
	tts.Tone
	name string
}

func (n named) Name() string { return n.name }

func TestEngineChoice(t *testing.T) {
	st, r, _ := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	s := NewService(st, r.Config)
	s.OpenEngine = func(string) (tts.Engine, error) { return named{name: "phonon"}, nil }
	opened := 0
	s.SystemEngine = func() (tts.Engine, error) { opened++; return named{name: SystemEngineName}, nil }
	defer s.Close()
	// No Phonon download and a fast phone: auto has no voice yet.
	if got := s.Status("demo", 1).State; got != "novoice" {
		t.Fatalf("auto without the pack = %s", got)
	}
	// The phone's voice needs no download.
	s.SetEngineChoice(EngineSystem)
	s.Want("demo", 1)
	waitFor(t, "ready with the phone's voice", func() bool { return s.Status("demo", 1).State == "ready" })
	if e := s.Engine(); e.Using != EngineSystem || e.Choice != EngineSystem || !e.HasSystem || opened != 1 {
		t.Errorf("engine = %+v, opened %d", e, opened)
	}
	// Rendering with the phone's voice must not count as the device's
	// (Phonon) speed.
	if _, ok := s.meter.rtf(); ok {
		t.Error("the phone's voice was measured as the device speed")
	}
	// Auto on a slow phone also picks it.
	s.SetEngineChoice(EngineAuto)
	for i := 0; i < 5; i++ {
		s.meter.add(15*time.Second, 10)
	}
	s.Want("demo", 1)
	if e := s.Engine(); e.Using != EngineSystem || e.Tier != "slow" {
		t.Errorf("slow phone, auto: %+v", e)
	}
	_ = context.Background
}

func TestPrepareRendersAhead(t *testing.T) {
	st, r, eng := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	fiveChapters(t, st)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Chapter 1 and three after it: 2, 4, 5 (3 is locked).
	n, err := s.Prepare(ctx, "demo", 1, 3)
	if err != nil || n != 4 {
		t.Fatalf("Prepare = %d, %v; want 4 ready", n, err)
	}
	for _, c := range []int{1, 2, 4, 5} {
		if got := s.status("demo", c).State; got != "ready" {
			t.Errorf("chapter %d: %s", c, got)
		}
	}
	if s.prepareN != 0 {
		t.Error("prepare window left set")
	}
}

func TestSpeedIgnoresSuspensionAndExpires(t *testing.T) {
	st, r, eng := setup(t)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	// A clip that "took" 5 minutes for 10 s of speech: the app was frozen.
	for i := 0; i < 5; i++ {
		s.onSpeak(5*time.Minute, 10)
	}
	if _, ok := s.meter.rtf(); ok {
		t.Error("suspended clips were measured")
	}
	// Background preparation isn't measured either.
	s.prepareN = 3
	for i := 0; i < 5; i++ {
		s.onSpeak(9*time.Second, 10)
	}
	s.prepareN = 0
	if _, ok := s.meter.rtf(); ok {
		t.Error("preparation was measured")
	}
	// An old "slow" verdict expires; a recent one stands.
	write := func(at time.Time) {
		data, _ := json.Marshal(DeviceSpeed{RTF: 1.4, Tier: "slow", At: at})
		_ = os.WriteFile(speedPath(), data, 0o644)
	}
	write(time.Now().Add(-4 * 24 * time.Hour))
	if _, ok := s.Speed(); ok {
		t.Error("a 4-day-old slow verdict still counts")
	}
	write(time.Now())
	if d, ok := s.Speed(); !ok || d.Tier != "slow" {
		t.Error("a fresh slow verdict was dropped")
	}
}

// A chapter plays only once all of it is made, however fast the device is.
func TestWholeChapter(t *testing.T) {
	cases := []struct {
		name       string
		ready, est int
		speed      float64
		complete   bool
		play       bool
		wait, pct  int
	}{
		{"a finished chapter plays", 600000, 600000, 0, true, true, 0, 100},
		{"a fast PC still waits for all of it", 300000, 600000, 3, false, false, 100, 50},
		{"this phone (0.9 of real time), from the start", 0, 600000, 1 / 0.9, false, false, 540, 0},
		{"almost all of it isn't enough", 599000, 600000, 3, false, false, 1, 99},
		{"longer than expected: nearly done, never 100%", 620000, 600000, 1, false, false, 1, 99},
		{"speed not known yet", 60000, 600000, 0, false, false, 0, 10},
		{"nothing known yet", 0, 0, 0, false, false, 0, 0},
	}
	for _, c := range cases {
		if play, wait, pct := wholeChapter(c.ready, c.est, c.speed, c.complete); play != c.play || wait != c.wait || pct != c.pct {
			t.Errorf("%s: play=%v wait=%d s pct=%d, want %v, %d s, %d", c.name, play, wait, pct, c.play, c.wait, c.pct)
		}
	}
}
