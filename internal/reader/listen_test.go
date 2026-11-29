package reader

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"novelarchiver/internal/library"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/tts"
)

func listenHandler(t *testing.T) *Handler {
	t.Helper()
	st, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &library.Book{Slug: "demo", Title: "Demo", Chapters: []library.Chapter{
		{Number: 1, Title: "Chapter 1", State: library.StateOK}, {Number: 2, Title: "Chapter 2", State: library.StateOK}}}
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	_ = st.WriteChapter("demo", 1, `<h1>Chapter 1: Start</h1><p>"Status Open!" Alex said.</p><p>A blue window appeared.</p>`)
	_ = st.WriteChapter("demo", 2, `<p>The second chapter.</p>`)
	ls := listen.NewService(st, listen.Config{Roles: listen.Roles{Narrator: "A", System: "B"}})
	ls.SetEngine(tts.Tone{})
	t.Cleanup(ls.Close)
	return &Handler{Store: st, Listen: ls}
}

func lget(t *testing.T, h http.Handler, path string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestListenRoutes(t *testing.T) {
	h := listenHandler(t)
	// The chapter page offers listening and loads the player.
	page := lget(t, h, "/library/demo/1").Body.String()
	for _, want := range []string{`data-listen="1"`, `id="listen"`, `id="ch-text"`, `/library/_listen/player.js`} {
		if !strings.Contains(page, want) {
			t.Errorf("chapter page lacks %s", want)
		}
	}
	if rec := lget(t, h, "/library/_listen/player.js"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
		t.Errorf("player.js: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	// Status kicks off rendering; poll until ready.
	var st listen.Status
	for i := 0; i < 500 && st.State != "ready"; i++ {
		_ = json.Unmarshal(lget(t, h, "/library/demo/listen/1").Body.Bytes(), &st)
		time.Sleep(10 * time.Millisecond)
	}
	if st.State != "ready" || st.Chapter == nil || len(st.Chapter.Blocks) == 0 {
		t.Fatalf("status = %+v", st)
	}
	var sc struct {
		Segments [][]any `json:"segments"`
	}
	_ = json.Unmarshal(lget(t, h, "/library/demo/listen/1/script").Body.Bytes(), &sc)
	if len(sc.Segments) != st.Chapter.Segments || len(sc.Segments[0]) != 6 {
		t.Errorf("script has %d segments, want %d", len(sc.Segments), st.Chapter.Segments)
	}
	// Blocks are served with Range support, so the player can seek.
	file := st.Chapter.Blocks[0].File
	if rec := lget(t, h, "/library/demo/listen/1/"+file, "Range", "bytes=0-99"); rec.Code != 206 || rec.Body.Len() != 100 {
		t.Errorf("range request: %d, %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := lget(t, h, "/library/demo/listen/1/..%2Fbook.json"); rec.Code == 200 {
		t.Error("block route must not serve other files")
	}
	// Position is remembered and shared with reading.
	if rec := lget(t, h, "/library/demo/listen/1/position?seg=2"); rec.Code != 204 {
		t.Errorf("position: %d", rec.Code)
	}
	if r := h.Store.Reading("demo"); r.Chapter != 1 || r.Seg != 2 {
		t.Errorf("reading = %+v", r)
	}
	if page := lget(t, h, "/library/demo/1").Body.String(); !strings.Contains(page, `data-seg="2"`) {
		t.Error("reopening the chapter should offer the saved sentence")
	}
	// The next chapter's text, for changing chapter without a reload.
	var part map[string]any
	_ = json.Unmarshal(lget(t, h, "/library/demo/2?part=json").Body.Bytes(), &part)
	if part["number"] != float64(2) || part["prev"] != float64(1) || part["listen"] != true || !strings.Contains(part["html"].(string), "second chapter") {
		t.Errorf("part = %v", part)
	}
}

func TestNoListenWithoutService(t *testing.T) {
	h := listenHandler(t)
	h.Listen = nil
	page := lget(t, h, "/library/demo/1").Body.String()
	if strings.Contains(page, `id="listen"`) || strings.Contains(page, "player.js") {
		t.Error("no listen button without a listen service (Android for now)")
	}
	if rec := lget(t, h, "/library/demo/listen/1"); rec.Code == 200 {
		t.Error("listen routes must be off without a service")
	}
}
