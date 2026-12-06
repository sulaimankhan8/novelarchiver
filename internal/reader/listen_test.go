package reader

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PuerkitoBio/goquery"

	"novelarchiver/internal/library"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/narrate"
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

// A chapter saved with a site's repeated text and page code shows and is
// read once, the highlight still lands on the words being read, and the
// saved file is left as it is.
func TestDamagedSavedChapter(t *testing.T) {
	h := listenHandler(t)
	saved := `<h1 class="ch-title">Chapter 1</h1>
<p>It was raining. Nobody spoke.</p>` +
		`<p>The lamp went out.1&#34;&gt; &lt;anno data-annotation-id=&#34;a-1&#34; data-title=&#34;The lamp went out.&#34;&gt;The lamp went out.<sup>1</sup>&lt;/anno&gt;</p>` +
		`<p> Steel Skin (B)]&#34;&gt; [2. Iron Skin (C) -&gt; Steel Skin (B)]</p>` +
		`<p>She lit a candle. &lt; Level Up! &gt; He smiled.</p>`
	if err := h.Store.WriteChapter("demo", 1, saved); err != nil {
		t.Fatal(err)
	}

	doc, err := goquery.NewDocumentFromReader(lget(t, h, "/library/demo/1").Body)
	if err != nil {
		t.Fatal(err)
	}
	shown := doc.Find("#ch-text")
	text := shown.Text()
	for _, once := range []string{"The lamp went out.", "Steel Skin (B)]", "< Level Up! >"} {
		if n := strings.Count(text, once); n != 1 {
			t.Errorf("the page shows %q %d times", once, n)
		}
	}
	for _, junk := range []string{"anno", "data-", `">`} {
		if strings.Contains(text, junk) {
			t.Errorf("the page still shows %q", junk)
		}
	}

	// Every segment's offsets pick out its own words on that page, the way
	// the player's highlight does (UTF-16 offsets into each block's text).
	script, err := h.Listen.Script("demo", 1)
	if err != nil {
		t.Fatal(err)
	}
	heard := ""
	for _, sg := range script.Segments {
		heard += sg.Spoken + "\n"
		if sg.Block < 0 {
			continue // the title, announced but not on the page
		}
		block := utf16.Encode([]rune(shown.Children().Eq(sg.Block).Text()))
		if sg.End > len(block) || string(utf16.Decode(block[sg.Start:sg.End])) != sg.Text {
			t.Errorf("the highlight for %q is off (block %d, %d to %d)", sg.Text, sg.Block, sg.Start, sg.End)
		}
		if strings.Contains(sg.Text, "Iron Skin") && sg.Kind != narrate.KindSystem {
			t.Errorf("the skill line is %s, not a System line", sg.Kind)
		}
	}
	if strings.Count(heard, "The lamp went out.") != 1 || strings.Contains(heard, "anno") || strings.Contains(heard, "data") {
		t.Errorf("read aloud:\n%s", heard)
	}

	if onDisk, _ := os.ReadFile(h.Store.ChapterPath("demo", 1)); string(onDisk) != saved {
		t.Error("the saved chapter was rewritten")
	}
}
