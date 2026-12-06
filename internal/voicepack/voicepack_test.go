package voicepack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmbeddedManifest(t *testing.T) {
	p := Phonon()
	if p.ID != "phonon-31m-en" || len(p.Files) < 40 || p.Bytes() < 70e6 {
		t.Fatalf("manifest: %s, %d files, %d bytes", p.ID, len(p.Files), p.Bytes())
	}
	seen := map[string]bool{}
	for _, f := range p.Files {
		if len(f.SHA256) != 64 || f.Size <= 0 || !strings.HasPrefix(f.URL, "https://huggingface.co/gradium/") || seen[f.Path] {
			t.Errorf("bad entry %+v", f)
		}
		seen[f.Path] = true
	}
	for _, need := range []string{"config.json", "tokenizer.json", "model.q8.gguf", "voices.jsonl", "voices/Miles.safetensors", "voices/Maeve.safetensors"} {
		if !seen[need] {
			t.Errorf("manifest lacks %s", need)
		}
	}
}

func TestVoiceHostManifest(t *testing.T) {
	p := VoiceHost()
	if p.ID != "voicehost-win-x64" || p.Version == "" {
		t.Fatalf("manifest: %+v", p)
	}
	have := map[string]bool{}
	for _, f := range p.Files {
		have[f.Path] = true
		// Release assets on a fixed tag: never "latest", which the download
		// page uses for InkShelfs itself. They're in the repo people download
		// the app from: the development repo may be private.
		if f.URL != "https://github.com/sulaimankhan8/novelarchiver/releases/download/"+p.Version+"/"+f.Path || len(f.SHA256) != 64 {
			t.Errorf("bad entry %+v", f)
		}
	}
	if !have["inkshelfs-voice.exe"] || !have["ptts_ffi.dll"] {
		t.Errorf("voice program files missing: %v", have)
	}
}

// testPack serves files from memory, supporting Range like Hugging Face.
func testPack(t *testing.T, data map[string]string) (Pack, *int32, func(path string)) {
	t.Helper()
	var requests int32
	broken := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		name := strings.TrimPrefix(r.URL.Path, "/")
		body, ok := data[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if broken[name] {
			body = strings.Repeat("x", len(body))
		}
		http.ServeContent(w, r, name, timeZero, strings.NewReader(body))
	}))
	t.Cleanup(srv.Close)
	var p Pack
	p.ID = "test"
	for name, body := range data {
		sum := sha256.Sum256([]byte(body))
		p.Files = append(p.Files, File{Path: name, URL: srv.URL + "/" + name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])})
	}
	return p, &requests, func(path string) { broken[path] = true }
}

func TestDownloadResumeAndVerify(t *testing.T) {
	data := map[string]string{"config.json": `{"a":1}`, "voices/A.safetensors": strings.Repeat("voice", 5000)}
	p, requests, breakFile := testPack(t, data)
	base := t.TempDir()
	dir := p.Dir(base)

	// A half-downloaded file from an earlier attempt is resumed, not restarted.
	stage := filepath.Join(dir+".partial", "voices")
	_ = os.MkdirAll(stage, 0o755)
	_ = os.WriteFile(filepath.Join(stage, "A.safetensors"), []byte(data["voices/A.safetensors"][:1000]), 0o644)

	var last Progress
	if err := Download(context.Background(), p, dir, func(pr Progress) { last = pr }); err != nil {
		t.Fatal(err)
	}
	if !p.Installed(dir) || last.Done != last.Total || last.Total != p.Bytes() {
		t.Fatalf("installed=%v progress=%+v", p.Installed(dir), last)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "voices", "A.safetensors")); string(got) != data["voices/A.safetensors"] {
		t.Error("resumed file is wrong")
	}
	if _, err := os.Stat(dir + ".partial"); !os.IsNotExist(err) {
		t.Error("staging folder left behind")
	}
	// Installed already: no requests.
	before := atomic.LoadInt32(requests)
	if err := Download(context.Background(), p, dir, nil); err != nil || atomic.LoadInt32(requests) != before {
		t.Errorf("re-download of an installed pack: %v, %d requests", err, atomic.LoadInt32(requests)-before)
	}

	// A damaged download is rejected and the old install stays untouched.
	p2, _, breakFile2 := testPack(t, map[string]string{"config.json": `{"a":2}`, "voices/A.safetensors": strings.Repeat("voice", 5000)})
	_ = breakFile
	p2.Version = "2" // an update
	breakFile2("config.json")
	err := Download(context.Background(), p2, dir, nil)
	if !errors.Is(err, ErrChecksum) {
		t.Errorf("err = %v, want ErrChecksum", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "config.json")); string(got) != `{"a":1}` {
		t.Error("a failed update must leave the old pack in place")
	}
}

func TestDownloadCancel(t *testing.T) {
	p, _, _ := testPack(t, map[string]string{"big.bin": strings.Repeat("z", 1<<20)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Download(ctx, p, p.Dir(t.TempDir()), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

var timeZero = time.Time{}
