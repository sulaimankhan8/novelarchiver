package narrate

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A chapter shaped like the real ones: h1 title, prose and dialogue, a status
// sheet between ****** rules, tagged System lines, a "..." beat, an author
// note, a kaomoji line and a scene break.
const chapter = `<h1>Chapter 3: Status Open!</h1>` +
	`<p>Chapter 3: Status Open!</p>` +
	`<p>*Poke*</p>` +
	`<p>&#34;Status Open!&#34; Alex said with excitement. A blue window appeared.</p>` +
	`<p>******</p>` +
	`<p>Alex Stratos</p><p>Age: 17</p><p>Mana: (N/A)</p><p>Strength - 1</p><p>Luck - 3</p><p>AP - 0</p>` +
	`<p class="sys">[Difficulty Level: Hell Mode]</p>` +
	`<p>******</p>` +
	`<p>“YEEEEEEEEEES!” Alex shouted. He’d been waiting for this.</p>` +
	`<p>&#34;...&#34;</p>` +
	`<p>&#34;(૭ ｡•̀ ᵕ •́｡ )૭&#34; (Expectant Soren)</p>` +
	`<p class="sys">&lt; Level Up! &gt;</p>` +
	`<p>Mr. Smith arrived at Lv. 45. Then he left.</p>` +
	`<p>———</p>` +
	`<p>Line one<br/>Line two</p>` +
	`<table class="sys-box"><tr><td>HP</td><td>120/150</td></tr><tr><td>MP</td><td>30/30</td></tr></table>` +
	`<p>(A/N: Thanks for reading! Two chapters tomorrow.)</p>`

func TestBuild(t *testing.T) {
	s, err := Build(chapter, Options{Chapter: 3, Title: "Chapter 3"})
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		kind   Kind
		spoken string
		pause  Pause
		box    int
	}
	wants := []want{
		{KindTitle, "Chapter three. Status Open!", PauseTitle, 0},
		{KindProse, "Poke.", PauseParagraph, 0},
		{KindDialogue, `"Status Open!"`, PauseSpeaker, 0},
		{KindProse, "Alex said with excitement.", PauseSentence, 0},
		{KindProse, "A blue window appeared.", PauseSystem, 0},
		{KindSystem, "Alex Stratos.", PauseLine, 1},
		{KindSystem, "Age: seventeen.", PauseLine, 1},
		{KindSystem, "Mana: none.", PauseLine, 1},
		{KindSystem, "Strength: one.", PauseLine, 1},
		{KindSystem, "Luck: three.", PauseLine, 1},
		{KindSystem, "A P: zero.", PauseLine, 1},
		{KindSystem, "Difficulty Level: Hell Mode.", PauseSystem, 1},
		{KindDialogue, `"yes!"`, PauseSpeaker, 0},
		{KindProse, "Alex shouted.", PauseSentence, 0},
		{KindProse, "He'd been waiting for this.", PauseBeat, 0},
		{KindProse, "Expectant Soren.", PauseSystem, 0},
		{KindSystem, "Level Up!", PauseSystem, 2},
		{KindProse, "Mr. Smith arrived at Level forty-five.", PauseSentence, 0},
		{KindProse, "Then he left.", PauseScene, 0},
		{KindProse, "Line one.", PauseParagraph, 0},
		{KindProse, "Line two.", PauseSystem, 0},
		{KindSystem, "H P: one hundred twenty of one hundred fifty.", PauseLine, 3},
		{KindSystem, "M P: thirty of thirty.", PauseSystem, 3},
		{KindNote, "Author's note: Thanks for reading!", PauseSentence, 0},
		{KindNote, "Two chapters tomorrow.", PauseEnd, 0},
	}
	if len(s.Segments) != len(wants) {
		for _, g := range s.Segments {
			t.Logf("%d %s %s %q", g.ID, g.Kind, g.Pause, g.Spoken)
		}
		t.Fatalf("got %d segments, want %d", len(s.Segments), len(wants))
	}
	for i, w := range wants {
		g := s.Segments[i]
		if g.Kind != w.kind || g.Spoken != w.spoken || g.Pause != w.pause || g.Box != w.box {
			t.Errorf("segment %d = {%s %q %s box%d}, want {%s %q %s box%d}", i, g.Kind, g.Spoken, g.Pause, g.Box,
				w.kind, w.spoken, w.pause, w.box)
		}
	}
	if len(s.Boxes) != 3 || !s.Boxes[0].IsStatus || s.Boxes[0].Lines != 7 || s.Boxes[1].IsStatus {
		t.Errorf("boxes = %+v", s.Boxes)
	}
	checkOffsets(t, chapter, s)
}

// checkOffsets confirms that every segment's (block, start, end) picks its
// own source text out of the block's textContent, counted in UTF-16 units
// as the browser's Range API does.
func checkOffsets(t *testing.T, fragment string, s *Script) {
	t.Helper()
	ctx := &html.Node{Type: html.ElementNode, Data: "article", DataAtom: atom.Article}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), ctx)
	if err != nil {
		t.Fatal(err)
	}
	var blocks [][]uint16
	var tags []string
	for _, n := range nodes {
		if n.Type == html.ElementNode {
			blocks = append(blocks, utf16.Encode([]rune(textContent(n))))
			tags = append(tags, n.Data)
		}
	}
	ws := regexp.MustCompile(`\s+`)
	for _, g := range s.Segments {
		if g.Block < 0 {
			continue
		}
		if g.Block >= len(blocks) || g.End > len(blocks[g.Block]) || g.Start > g.End {
			t.Errorf("segment %d: offsets %d:%d:%d out of range", g.ID, g.Block, g.Start, g.End)
			continue
		}
		if tags[g.Block] == "table" {
			continue // cells are joined with a synthetic ": "
		}
		got := ws.ReplaceAllString(string(utf16.Decode(blocks[g.Block][g.Start:g.End])), " ")
		if got != ws.ReplaceAllString(g.Text, " ") {
			t.Errorf("segment %d: range text %q, segment text %q", g.ID, got, g.Text)
		}
	}
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func TestSplitSentences(t *testing.T) {
	cases := map[string][]string{
		`"Hey!" he said. She left.`:                {`"Hey!" he said.`, `She left.`},
		`Mr. Smith met Dr. Who at 3.5 km.`:         {`Mr. Smith met Dr. Who at 3.5 km.`},
		`Wait... then what? Nothing.`:              {`Wait... then what?`, `Nothing.`},
		`Remember... ANY FAVOR.`:                   {`Remember...`, `ANY FAVOR.`},
		`J. K. Rowling wrote it. "Really?" Yes.`:   {`J. K. Rowling wrote it.`, `"Really?"`, `Yes.`},
		`He reached Lv. 5 today. No. 1 contender.`: {`He reached Lv. 5 today.`, `No. 1 contender.`},
	}
	for in, want := range cases {
		rs := []rune(in)
		var got []string
		for _, r := range splitSentences(rs) {
			got = append(got, string(rs[r[0]:r[1]]))
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("splitSentences(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

func TestUnits(t *testing.T) {
	long := strings.Repeat("The wind howled across the plains, ", 14) + "and then it stopped."
	s := &Script{Segments: []Segment{
		{ID: 0, Speaker: "narrator", Spoken: "Alex looked at the floating islands in the distance, and his heart started beating wildly.", Pause: PauseParagraph},
		{ID: 1, Speaker: "narrator", Spoken: "Yes.", Pause: PauseSentence},
		{ID: 2, Speaker: "narrator", Spoken: "He was finally here.", Pause: PauseSentence},
		{ID: 3, Speaker: "narrator", Spoken: "It was real.", Pause: PauseParagraph},
		{ID: 4, Speaker: "system", Spoken: "Level Up!", Pause: PauseSystem},
		{ID: 5, Speaker: "narrator", Spoken: long, Pause: PauseEnd},
	}}
	units := Units(s, 0, DefaultChunk)
	// The first sentence is cut at its comma for fast first audio.
	if units[0].Parts != 2 || units[0].Text != "Alex looked at the floating islands in the distance," || units[0].Pause != PauseClause {
		t.Fatalf("first unit = %+v", units[0])
	}
	if units[1].Text != "and his heart started beating wildly." || units[1].Pause != PauseParagraph {
		t.Errorf("second unit = %+v", units[1])
	}
	// "Yes." merges forward with the next short sentences of the same voice.
	if got := units[2]; len(got.Segs) != 3 || got.Text != "Yes. He was finally here. It was real." || got.Pause != PauseParagraph {
		t.Errorf("merged unit = %+v", got)
	}
	if units[3].Speaker != "system" {
		t.Errorf("system line must not merge into narration: %+v", units[3])
	}
	for _, u := range units[4:] {
		if n := len([]rune(u.Text)); n > DefaultChunk.Max {
			t.Errorf("unit over Max (%d): %q", n, u.Text)
		}
	}
	if last := units[len(units)-1]; last.Pause != PauseEnd || last.Part != last.Parts {
		t.Errorf("last piece = %+v", last)
	}
	// Starting mid-chapter splits the new first sentence instead.
	if u := Units(s, 2, DefaultChunk); u[0].Segs[0] != 2 || len(u[0].Segs) != 1 {
		t.Errorf("Units from 2 = %+v", u[0])
	}
}

// TestLibrary runs the segmenter over a real library when NARRATE_LIBRARY
// points at one: every chapter must build, and every offset must round-trip.
func TestLibrary(t *testing.T) {
	root := os.Getenv("NARRATE_LIBRARY")
	if root == "" {
		t.Skip("set NARRATE_LIBRARY to a library folder to run")
	}
	files, _ := filepath.Glob(filepath.Join(root, "*", "chapters", "*.html"))
	if len(files) == 0 {
		t.Skip("no chapters")
	}
	segs := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s, err := Build(string(data), Options{})
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		segs += len(s.Segments)
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(f)))+"/"+filepath.Base(f), func(t *testing.T) { checkOffsets(t, string(data), s) })
	}
	t.Logf("%d chapters, %d segments", len(files), segs)
}
