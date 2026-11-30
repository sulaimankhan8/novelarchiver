package listen

import (
	"context"
	"encoding/json"
	"math"
	"math/rand"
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

func TestPlayThrough(t *testing.T) {
	cases := []struct {
		name                    string
		pos, ready, est, blocks int
		speed, rate             float64
		complete                bool
		play                    bool
		waitMin, waitMax        int
	}{
		{"a finished chapter plays", 0, 600000, 600000, 40, 0, 1, true, true, 0, 0},
		{"a PC (3x) plays as soon as its first short blocks are ready", 0, 5000, 600000, 1, 3, 1, false, true, 0, 0},
		{"a phone with two short blocks ready waits for the next one", 0, 4000, 400000, 2, 1.34, 1, false, false, 5, 25},
		{"a phone a bit faster than playback goes once a block's worth is ready", 0, 24000, 400000, 3, 1.34, 1, false, true, 0, 0},
		{"a phone slower than real time waits for much of it", 0, 20000, 600000, 3, 0.7, 1, false, false, 380, 460},
		{"listening at 1.5x outruns a phone that keeps up at 1x", 0, 20000, 600000, 3, 1.5, 1.5, false, false, 60, 110},
		{"speed not known yet, a little ready", 0, 3500, 0, 1, 0, 1, false, false, 0, 0},
		{"speed not known yet, 10 s ready", 0, 10500, 0, 2, 0, 1, false, true, 0, 0},
		{"nothing ready to play", 5000, 5000, 600000, 2, 3, 1, false, false, 1, 8},
		{"near the end, only what's left counts", 590000, 595000, 600000, 40, 3, 1, false, false, 1, 10},
	}
	for _, c := range cases {
		play, wait := PlayThrough(c.pos, c.ready, c.est, c.blocks, c.speed, c.rate, c.complete)
		if play != c.play || wait < c.waitMin || wait > c.waitMax {
			t.Errorf("%s: play=%v wait=%d s, want play=%v wait %d-%d s", c.name, play, wait, c.play, c.waitMin, c.waitMax)
		}
	}
}

// Whatever the device and the listening speed: once PlayThrough says go,
// playback never catches up with the voice, and its wait is about right.
func TestPlayThroughNeverStops(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	for n := 0; n < 3000; n++ {
		speed := 0.4 + 3*rng.Float64()
		rate := []float64{0.75, 1, 1.25, 1.5, 2, 3}[rng.Intn(6)]
		// Blocks run 0-6 s past their target; the voice varies by 10%.
		var ends, at []float64 // each block's end (chapter s) and when it's made
		total, now := 60+900*rng.Float64(), 0.0
		for pos := 0.0; pos < total; {
			size := math.Min(float64(blockTargetMs(len(ends)))/1000+6*rng.Float64(), total-pos)
			size = math.Max(size, 0.5)
			now += size / (speed * (0.9 + 0.2*rng.Float64()))
			pos += size
			ends, at = append(ends, pos), append(at, now)
		}
		est := int(total * 1000 * (0.97 + 0.06*rng.Float64()))
		last := len(ends) - 1
		start, firstWait, asked := -1.0, 0, 0.0
		for tick := 0.0; start < 0; tick++ {
			ready, blocks := 0.0, 0
			for k := range ends {
				if at[k] <= tick {
					ready, blocks = ends[k], k+1
				}
			}
			if blocks == 0 {
				continue
			}
			play, wait := PlayThrough(0, int(ready*1000), est, blocks, speed, rate, blocks > last)
			if play {
				start = tick
			} else if firstWait == 0 {
				firstWait, asked = wait, tick
			}
		}
		for k := 1; k <= last; k++ {
			if need := start + ends[k-1]/rate; at[k] > need+0.01 {
				t.Fatalf("speed %.2f, rate %.2f: block %d of %d made at %.1f s, needed at %.1f s (started at %.1f s)",
					speed, rate, k, last, at[k], need, start)
			}
		}
		if took := start - asked; firstWait > 60 && (took > float64(firstWait)*1.35 || took < float64(firstWait)*0.4) {
			t.Errorf("speed %.2f, rate %.2f: said %d s, took %.0f s", speed, rate, firstWait, took)
		}
	}
}
