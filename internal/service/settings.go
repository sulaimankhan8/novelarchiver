package service

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings are the user's preferences. They live next to the library
// (settings.json), so they survive clearing the WebView's data and travel
// in backups.
type Settings struct {
	Theme  string `json:"theme"`  // light, sepia, dark, system
	Chime  bool   `json:"chime"`  // sound when a download finishes
	Notify bool   `json:"notify"` // system notifications
	// Kinds of notification that are turned off. They're kept as what's
	// off, so settings saved before there were kinds stay as they were.
	MuteNeeds    bool   `json:"muteNeeds"`    // a site needs you
	MuteNew      bool   `json:"muteNew"`      // new chapters
	MuteDone     bool   `json:"muteDone"`     // finished downloads
	Speed        string `json:"speed"`        // gentle, balanced, fast
	KeepImages   bool   `json:"keepImages"`   // default for new novels
	UpdateOnOpen bool   `json:"updateOnOpen"` // check for new chapters when the app opens
	KeepUpNew    bool   `json:"keepUpNew"`    // Keep up to date starts on for new novels
	WifiOnly     bool   `json:"wifiOnly"`     // Android: pause on mobile data
	// Listen mode keeps audio for recent chapters only: at most this many
	// chapters (5, 10, 20, 50) and this many MB (250, 500, 1000, 2000).
	ListenChapters int `json:"listenChapters"`
	ListenMB       int `json:"listenMB"`
	// The voices that read the story and the System's lines.
	ListenNarrator string `json:"listenNarrator"`
	ListenSystem   string `json:"listenSystem"`
	// ListenPauses is the pause length between sentences and paragraphs:
	// "short", "normal" or "long".
	ListenPauses string `json:"listenPauses"`
	// ListenEngine is which voice reads on Android: "auto" (Phonon, or the
	// phone's own voice on phones too slow for it), "phonon" or "system".
	ListenEngine string `json:"listenEngine"`
	// What is read aloud: System boxes ("auto", "full", "first", "skip"),
	// author and translator notes ("auto", "read", "end", "skip") and the
	// chime for passed-over boxes ("off", "subtle", "game").
	ListenBoxes string `json:"listenBoxes"`
	ListenNotes string `json:"listenNotes"`
	ListenChime string `json:"listenChime"`
	// Who speaks ("narrator", "system" = narrator and System, "full" =
	// characters too) and how the System sounds ("clean", "speaker",
	// "room").
	ListenCast  string `json:"listenCast"`
	ListenSound string `json:"listenSound"`
}

// ListenLimits is the audio cache size: chapters and bytes.
func (s Settings) ListenLimits() (chapters int, bytes int64) {
	return s.ListenChapters, int64(s.ListenMB) << 20
}

// DefaultListenChapters and DefaultListenMB size the listening audio cache
// until the user picks: phones use less (mobile sets 5 and 250).
var DefaultListenChapters, DefaultListenMB = 10, 500

// DefaultSettings are used until the user changes something.
func DefaultSettings() Settings {
	return Settings{Theme: "system", Chime: true, Notify: true, Speed: "balanced",
		KeepImages: true, UpdateOnOpen: true, KeepUpNew: true, WifiOnly: true, ListenChapters: DefaultListenChapters, ListenMB: DefaultListenMB,
		ListenNarrator: "Miles", ListenSystem: "Maeve", ListenPauses: "normal", ListenEngine: "auto",
		ListenBoxes: "auto", ListenNotes: "auto", ListenChime: "subtle", ListenCast: "system", ListenSound: "speaker"}
}

func (s Settings) speed() int {
	switch s.Speed {
	case "gentle":
		return 2
	case "fast":
		return 8
	}
	return 4
}

func (s *Settings) normalise() {
	d := DefaultSettings()
	switch s.Theme {
	case "light", "sepia", "dark", "system":
	default:
		s.Theme = d.Theme
	}
	switch s.Speed {
	case "gentle", "balanced", "fast":
	default:
		s.Speed = d.Speed
	}
	switch s.ListenChapters {
	case 5, 10, 20, 50:
	default:
		s.ListenChapters = d.ListenChapters
	}
	switch s.ListenMB {
	case 250, 500, 1000, 2000:
	default:
		s.ListenMB = d.ListenMB
	}
	if s.ListenNarrator == "" || len(s.ListenNarrator) > 80 {
		s.ListenNarrator = d.ListenNarrator
	}
	switch s.ListenBoxes {
	case "auto", "full", "first", "skip":
	default:
		s.ListenBoxes = d.ListenBoxes
	}
	switch s.ListenNotes {
	case "auto", "read", "end", "skip":
	default:
		s.ListenNotes = d.ListenNotes
	}
	switch s.ListenCast {
	case "narrator", "system", "full":
	default:
		s.ListenCast = d.ListenCast
	}
	switch s.ListenSound {
	case "clean", "speaker", "room":
	default:
		s.ListenSound = d.ListenSound
	}
	switch s.ListenChime {
	case "off", "subtle", "game":
	default:
		s.ListenChime = d.ListenChime
	}
	switch s.ListenEngine {
	case "auto", "phonon", "system":
	default:
		s.ListenEngine = d.ListenEngine
	}
	switch s.ListenPauses {
	case "short", "normal", "long":
	default:
		s.ListenPauses = d.ListenPauses
	}
	if s.ListenSystem == "" || len(s.ListenSystem) > 80 {
		s.ListenSystem = d.ListenSystem
	}
}

func (a *Service) settingsPath() string { return a.besideLibrary("settings.json") }

// besideLibrary is a file in the folder that holds the library ("" if it
// couldn't be opened).
func (a *Service) besideLibrary(name string) string {
	if a.store == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(a.store.Root), name)
}

func (a *Service) loadSettings() {
	a.settings = DefaultSettings()
	p := a.settingsPath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	// Checking when the app opens is on for new installs only. Whoever
	// already had a library, and never turned it on, had it off.
	if books, _ := a.store.List(); err == nil || len(books) > 0 {
		a.settings.UpdateOnOpen = false
	}
	if err == nil {
		s := a.settings
		if json.Unmarshal(data, &s) == nil {
			s.normalise()
			a.settings = s
		}
	}
}

// GetSettings returns the saved preferences.
func (a *Service) GetSettings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

// SaveSettings stores the preferences.
func (a *Service) SaveSettings(s Settings) (Settings, error) {
	if err := a.ready(); err != nil {
		return s, err
	}
	s.normalise()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return s, err
	}
	p := a.settingsPath()
	if err := os.WriteFile(p+".tmp", data, 0o644); err != nil {
		return s, err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return s, err
	}
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
	return s, nil
}
