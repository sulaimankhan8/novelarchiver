package listen

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"sync"
	"time"
)

// Device tiers (see docs/research/listen-spikes.md, S2):
//
//	live   RTF <= 0.5   renders far faster than it plays
//	ahead  0.5 < RTF <= 1.0   keeps up, just: render a few chapters ahead
//	       and start once about 30 s is ready
//	slow   RTF > 1.0    can't keep up: the phone's own voice reads live
//
// The tier comes from real rendering, not only from the two-sentence
// check (Calibrate): a phone that scores 0.6 cold runs at 0.9 once warm.

// speedMeter keeps a running real-time factor from the clips rendered.
type speedMeter struct {
	mu        sync.Mutex
	took, aud float64 // seconds, decayed
	saved     time.Time
	savedRTF  float64
}

// add records one synthesized clip.
func (m *speedMeter) add(took time.Duration, audioSec float64) (rtf float64, ok bool) {
	if audioSec <= 0 {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Decay so the last few minutes of audio count most.
	const keep = 0.98
	m.took = m.took*keep + took.Seconds()
	m.aud = m.aud*keep + audioSec
	if m.aud < 20 { // too little audio to judge
		return 0, false
	}
	return m.took / m.aud, true
}

func (m *speedMeter) rtf() (float64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.aud < 20 {
		return 0, false
	}
	return m.took / m.aud, true
}

// onSpeak is the Renderer's hook: measure, and now and then store the
// result as the device speed so the tier follows real use.
func (s *Service) onSpeak(took time.Duration, audioSec float64) {
	// Wall-clock time includes any time the app was frozen or the phone
	// asleep (Realme freezes background work with the screen off): a clip
	// far slower than this device's usual speed was suspended, not slow.
	// (A fixed limit hid genuinely slow phones, which then never left the
	// "keeps up" tier.) Background preparation isn't timed at all, for the
	// same reason.
	if audioSec > 0 {
		r := took.Seconds() / audioSec
		limit := 10.0
		if cur, ok := s.meter.rtf(); ok {
			limit = math.Max(2, 4*cur)
		}
		if r > limit {
			return
		}
	}
	s.mu.Lock()
	preparing := s.prepareN > 0
	s.mu.Unlock()
	if preparing {
		return
	}
	rtf, ok := s.meter.add(took, audioSec)
	if !ok {
		return
	}
	m := &s.meter
	m.mu.Lock()
	due := time.Since(m.saved) > time.Minute && (m.savedRTF == 0 || abs(rtf-m.savedRTF) > 0.05)
	if due {
		m.saved, m.savedRTF = time.Now(), rtf
	}
	m.mu.Unlock()
	if due {
		d := DeviceSpeed{RTF: rtf, Tier: tierFor(rtf), At: time.Now(), Measured: true}
		if data, err := json.Marshal(d); err == nil {
			_ = os.MkdirAll(VoicesDir(), 0o755)
			_ = os.WriteFile(speedPath(), data, 0o644)
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// CurrentSpeed is the best estimate of this device's speed: measured while
// rendering if there's enough, else the stored check (zero if neither).
func (s *Service) CurrentSpeed() DeviceSpeed {
	if rtf, ok := s.meter.rtf(); ok {
		return DeviceSpeed{RTF: rtf, Tier: tierFor(rtf), At: time.Now(), Measured: true}
	}
	d, _ := s.Speed()
	return d
}

// ahead is how many chapters after the one playing are rendered: one when
// the device is fast, a few when it only just keeps up.
func (s *Service) ahead() int {
	if s.Ahead > 0 {
		return s.Ahead
	}
	if s.prepareN > 0 {
		return s.prepareN
	}
	switch s.CurrentSpeed().Tier {
	case "ahead", "slow":
		return 3
	}
	return 1
}

// ---- which voice engine ---------------------------------------------------

// Engine choices (Android: Settings > Listening > Voice).
const (
	EngineAuto   = "auto"   // Phonon, or the phone's voice on slow phones
	EnginePhonon = "phonon" // always Phonon (needs the download)
	EngineSystem = "system" // the phone's own text-to-speech
)

// SetEngineChoice picks the voice engine; a change takes effect for the
// next chapter rendered (chapters made with the other voice render again).
func (s *Service) SetEngineChoice(choice string) {
	switch choice {
	case EnginePhonon, EngineSystem:
	default:
		choice = EngineAuto
	}
	s.mu.Lock()
	if s.engineChoice == choice || (s.engineChoice == "" && choice == EngineAuto) {
		s.mu.Unlock()
		return
	}
	s.engineChoice = choice
	if s.cancel != nil {
		s.cancel()
	}
	engine := s.engine
	s.engine, s.r, s.voiceOK = nil, nil, nil
	s.fresh = map[job]bool{}
	s.previews = nil
	s.Config.GainDB = nil
	s.mu.Unlock()
	if engine != nil {
		_ = engine.Close()
	}
	s.kick()
}

// useSystem reports whether the phone's voice should read. Callers hold s.mu.
func (s *Service) useSystem() bool {
	if s.SystemEngine == nil {
		return false
	}
	switch s.engineChoice {
	case EngineSystem:
		return true
	case EnginePhonon:
		return false
	}
	return s.CurrentSpeed().Tier == "slow"
}

// EngineInfo tells the Settings screen which voice is reading and why.
type EngineInfo struct {
	Choice    string  `json:"choice"`         // auto, phonon, system
	Using     string  `json:"using"`          // phonon or system (or "" before the first use)
	HasSystem bool    `json:"hasSystem"`      // this platform offers the phone's voice
	Tier      string  `json:"tier,omitempty"` // live, ahead, slow
	RTF       float64 `json:"rtf,omitempty"`  // seconds of work per second of speech
	Measured  bool    `json:"measured,omitempty"`
}

// Engine reports the engine choice and the device speed.
func (s *Service) Engine() EngineInfo {
	d := s.CurrentSpeed()
	s.mu.Lock()
	defer s.mu.Unlock()
	info := EngineInfo{Choice: s.engineChoice, HasSystem: s.SystemEngine != nil, Tier: d.Tier, RTF: d.RTF, Measured: d.Measured}
	if info.Choice == "" {
		info.Choice = EngineAuto
	}
	if s.r != nil {
		info.Using = EnginePhonon
		if s.r.Engine.Name() == SystemEngineName {
			info.Using = EngineSystem
		}
	}
	return info
}

// SystemEngineName is the Name() the phone's-voice engine reports.
const SystemEngineName = "system"

// ---- preparing ahead with the app closed (Android, while charging) ---------

// Prepare renders chapter ch and the n chapters after it (skipping ones that
// can't be read aloud), and returns how many are ready once all are, or
// when ctx ends. Android runs it while the phone charges, so the next
// chapters are ready before you listen. It does nothing when the phone's
// own voice reads (that is fast enough live).
func (s *Service) Prepare(ctx context.Context, slug string, ch, n int) (int, error) {
	if err := s.Available(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	system := s.r != nil && s.r.Engine.Name() == SystemEngineName
	s.prepareN = n
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.prepareN = 0
		s.mu.Unlock()
	}()
	if system {
		return 0, nil
	}
	s.Want(slug, ch)
	for {
		s.mu.Lock()
		targets := append([]int{ch}, s.aheadList(slug, ch)...)
		ready, open := 0, 0
		for _, c := range targets {
			j := job{slug: slug, ch: c}
			if s.isFresh(j) {
				ready++
			} else if _, failed := s.errs[j]; !failed {
				open++
			}
		}
		s.mu.Unlock()
		if open == 0 {
			return ready, nil
		}
		select {
		case <-ctx.Done():
			return ready, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
