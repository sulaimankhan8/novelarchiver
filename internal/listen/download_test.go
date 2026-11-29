package listen

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"novelarchiver/internal/voicepack"
)

// TestDownloadVoiceAndProgram runs the real Settings download end to end
// against a local stand-in for Hugging Face and the GitHub release (the
// files come from an existing voice install and build\voice), into an empty
// voices folder, then speaks a preview through the downloaded voice
// program. It needs those local files, so it skips on machines without them.
func TestDownloadVoiceAndProgram(t *testing.T) {
	src := map[string]string{} // download URL -> local file
	phonon, vh := voicepack.Phonon(), voicepack.VoiceHost()
	localPhonon := phonon.Dir(VoicesDir())
	localBuild, _ := filepath.Abs(filepath.Join("..", "..", "build", "voice"))
	for _, f := range phonon.Files {
		src[f.URL] = filepath.Join(localPhonon, filepath.FromSlash(f.Path))
	}
	for _, f := range vh.Files {
		src[f.URL] = filepath.Join(localBuild, f.Path)
	}
	for u, p := range src {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("needs local voice files (%s for %s)", p, u)
		}
	}

	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		orig := r.URL.Query().Get("u")
		p, ok := src[orig]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, p)
	}))
	defer srv.Close()
	old := voicepack.Client
	voicepack.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		// Send every download to the stand-in, keeping the original URL.
		r2 := r.Clone(r.Context())
		r2.URL, _ = url.Parse(srv.URL + "/?u=" + url.QueryEscape(r.URL.String()))
		r2.Host = r2.URL.Host
		return http.DefaultTransport.RoundTrip(r2)
	})}
	defer func() { voicepack.Client = old }()

	t.Setenv("LOCALAPPDATA", t.TempDir()) // an empty voices folder
	t.Setenv("INKSHELFS_VOICEHOST", "")
	st, r, _ := setup(t)
	s := NewService(st, Config{Roles: Roles{Narrator: "Miles", System: "Maeve"}})
	_ = r
	defer s.Close()

	before := s.PackStatus()
	if before.Installed || before.Program || before.SizeBytes != phonon.Bytes()+vh.Bytes() {
		t.Fatalf("before download: %+v", before)
	}
	var events int32
	s.OnPack = func(PackStatus) { atomic.AddInt32(&events, 1) }
	s.DownloadPack()
	deadline := time.Now().Add(2 * time.Minute)
	for s.PackStatus().Downloading && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	after := s.PackStatus()
	if !after.Installed || !after.Program || after.Error != "" || len(after.Voices) != 37 || after.SizeBytes != 0 {
		t.Fatalf("after download: installed=%v program=%v err=%q voices=%d left=%d", after.Installed, after.Program, after.Error, len(after.Voices), after.SizeBytes)
	}
	if after.Done != after.Total || atomic.LoadInt32(&events) < 3 {
		t.Errorf("progress %d/%d, %d events", after.Done, after.Total, events)
	}
	if got := int(atomic.LoadInt32(&requests)); got != len(phonon.Files)+len(vh.Files) {
		t.Errorf("%d requests, want %d", got, len(phonon.Files)+len(vh.Files))
	}
	exe, model, err := FindVoice()
	if err != nil || filepath.Dir(exe) != vh.Dir(VoicesDir()) || model != phonon.Dir(VoicesDir()) {
		t.Fatalf("FindVoice = %s, %s, %v", exe, model, err)
	}
	// The downloaded program really speaks.
	wav, err := s.Preview("Maeve")
	if err != nil || !bytes.HasPrefix(wav, []byte("RIFF")) || len(wav) < 24000*2*3 {
		t.Fatalf("preview through the downloaded program: %v (%d bytes)", err, len(wav))
	}
	// Downloading again does nothing.
	n := atomic.LoadInt32(&requests)
	s.DownloadPack()
	time.Sleep(200 * time.Millisecond)
	for s.PackStatus().Downloading {
		time.Sleep(50 * time.Millisecond)
	}
	if atomic.LoadInt32(&requests) != n {
		t.Error("an installed voice was downloaded again")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
