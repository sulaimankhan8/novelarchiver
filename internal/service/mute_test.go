package service

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Settings saved before there were kinds of notification keep working as
// they did: all on, or all off.
func TestOldNotificationSettingsStay(t *testing.T) {
	for _, on := range []bool{true, false} {
		a := newTestService(t)
		saved := `{"theme":"dark","notify":false}`
		if on {
			saved = `{"theme":"dark","notify":true}`
		}
		if err := os.WriteFile(a.settingsPath(), []byte(saved), 0o644); err != nil {
			t.Fatal(err)
		}
		a.loadSettings()
		s := a.GetSettings()
		if s.Notify != on || s.MuteNeeds || s.MuteNew || s.MuteDone {
			t.Errorf("notify %v became %v, with needs %v, new %v and done %v turned off", on, s.Notify, s.MuteNeeds, s.MuteNew, s.MuteDone)
		}
	}
}

// The page adds what it's sent to what it has, so every kind must always be
// sent: one that's left out when it's false could never be turned back on.
func TestNotificationKindsAreAlwaysSent(t *testing.T) {
	data, err := json.Marshal(Settings{})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"notify":false`, `"muteNeeds":false`, `"muteNew":false`, `"muteDone":false`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("%s is left out of %s", key, data)
		}
	}
}

func TestNotificationKindsAreSaved(t *testing.T) {
	a := newTestService(t)
	s := a.GetSettings()
	s.Notify, s.MuteNew = true, true
	if _, err := a.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a.loadSettings()
	if got := a.GetSettings(); !got.Notify || got.MuteNeeds || !got.MuteNew || got.MuteDone {
		t.Errorf("saved %+v, read back %+v", s, got)
	}
}
