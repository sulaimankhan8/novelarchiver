package listen

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"novelarchiver/internal/tts"
	"novelarchiver/internal/voicepack"
)

func TestReadVoices(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "voices"), 0o755)
	lines := `{"name":"Miles","language":"en","locale":"en-us","gender":"male","description":"Resonant"}
{"name":"Maeve","language":"en","locale":"en-gb","gender":"female"}
{"name":"Master Aldric","language":"en","locale":"characters"}
{"name":"Nele","language":"de","locale":"de-de","gender":"female"}
{"name":"Ghost","language":"en","locale":"en-us","gender":"female"}
`
	_ = os.WriteFile(filepath.Join(dir, "voices.jsonl"), []byte(lines), 0o644)
	for _, n := range []string{"Miles", "Maeve", "Master Aldric", "Nele"} { // no file for Ghost
		_ = os.WriteFile(filepath.Join(dir, "voices", n+".safetensors"), []byte("x"), 0o644)
	}
	got := readVoices(dir)
	want := []VoiceInfo{{"Miles", "US male", "Resonant"}, {"Maeve", "UK female", ""}, {"Master Aldric", "Characters", ""}}
	if len(got) != len(want) {
		t.Fatalf("voices = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("voice %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSetRolesAndPreview(t *testing.T) {
	st, r, eng := setup(t)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	s.Want("demo", 1)
	waitFor(t, "ready", func() bool { return s.Status("demo", 1).State == "ready" })
	key := s.Status("demo", 1).Chapter.Key

	// New voices: the chapter is no longer fresh and renders again.
	s.SetRoles(Roles{Narrator: "B", System: "A"})
	s.Want("demo", 1)
	waitFor(t, "re-rendered", func() bool {
		st := s.Status("demo", 1)
		return st.State == "ready" && st.Chapter.Key != key
	})

	// Previews are WAV, cached per voice.
	calls := eng.calls
	a, err := s.Preview("A")
	if err != nil || !bytes.HasPrefix(a, []byte("RIFF")) || len(a) < 10000 {
		t.Fatalf("preview: %v, %d bytes", err, len(a))
	}
	if _, _ = s.Preview("A"); eng.calls != calls+1 {
		t.Errorf("second preview synthesized again (%d calls)", eng.calls-calls)
	}
}

func TestInProcessEngineAndCalibrate(t *testing.T) {
	st, r, eng := setup(t)
	SetVoicesDir(t.TempDir())
	defer SetVoicesDir("")
	s := NewService(st, r.Config)
	opened := 0
	s.OpenEngine = func(string) (tts.Engine, error) { opened++; return eng, nil }
	defer s.Close()
	// No voice yet: no program is needed in-process, only the voice.
	ps := s.PackStatus()
	if !ps.Program || ps.Installed || ps.SizeBytes != voicepack.Phonon().Bytes() {
		t.Fatalf("pack status = %+v", ps)
	}
	if got := s.Status("demo", 1).State; got != "novoice" {
		t.Fatalf("state before the voice is installed = %s", got)
	}
	// Pretend the pack is installed.
	installFakePack(t)
	s.mu.Lock()
	s.voiceOK = nil
	s.mu.Unlock()
	s.Want("demo", 1)
	waitFor(t, "ready", func() bool { return s.Status("demo", 1).State == "ready" })
	if opened != 1 {
		t.Errorf("engine opened %d times", opened)
	}
	d, err := s.Calibrate()
	if err != nil || d.RTF <= 0 || d.Tier != "live" {
		t.Fatalf("calibrate = %+v, %v", d, err)
	}
	if saved, ok := s.Speed(); !ok || saved.Tier != d.Tier {
		t.Errorf("speed not saved: %+v", saved)
	}
	if tierFor(0.9) != "ahead" || tierFor(1.3) != "slow" {
		t.Error("tiers")
	}
}

// installFakePack writes a pack folder whose files have the manifest's
// sizes, so Installed is true (contents don't matter to a fake engine).
func installFakePack(t *testing.T) {
	t.Helper()
	p := voicepack.Phonon()
	dir := p.Dir(VoicesDir())
	for _, f := range p.Files {
		path := filepath.Join(dir, filepath.FromSlash(f.Path))
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		fh, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		_ = fh.Truncate(f.Size)
		fh.Close()
	}
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"ID":"`+p.ID+`","Version":"`+p.Version+`"}`), 0o644)
}
