package listen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/voicepack"
)

// fakeVoices installs a voice list: narrator A, System B, and four more.
func fakeVoices(t *testing.T) {
	t.Helper()
	SetVoicesDir(t.TempDir())
	t.Cleanup(func() { SetVoicesDir("") })
	dir := voicepack.Phonon().Dir(VoicesDir())
	_ = os.MkdirAll(filepath.Join(dir, "voices"), 0o755)
	var lines []string
	for _, v := range [][3]string{{"A", "en-us", "male"}, {"B", "en-gb", "female"}, {"Cleo", "en-us", "female"},
		{"Dana", "en-gb", "female"}, {"Ezra", "en-us", "male"}, {"Finn", "en-gb", "male"}} {
		lines = append(lines, `{"name":"`+v[0]+`","language":"en","locale":"`+v[1]+`","gender":"`+v[2]+`"}`)
		_ = os.WriteFile(filepath.Join(dir, "voices", v[0]+".safetensors"), []byte("x"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(dir, "voices.jsonl"), []byte(strings.Join(lines, "\n")), 0o644)
}

func castBook(t *testing.T, st *library.Store) *library.Book {
	t.Helper()
	b := &library.Book{Slug: "cast", Title: "Cast", Chapters: []library.Chapter{
		{Number: 1, Title: "Chapter 1", State: library.StateOK}, {Number: 2, Title: "Chapter 2", State: library.StateOK}}}
	_ = st.Save(b)
	_ = st.WriteChapter("cast", 1, `<p>"Get out of my way," said Lily, and she pushed past him.</p>`+
		`<p>Alex frowned. "You'll regret that." He turned to go.</p>`+
		`<p>"I doubt it very much," Lily said. She smiled at her own words.</p>`+
		`<p>"We'll see," said Alex. He shrugged his shoulders.</p>`)
	_ = st.WriteChapter("cast", 2, `<p>The rain fell all day long.</p><p>"Wet," said Alex. He sighed.</p>`)
	return b
}

func TestFullCast(t *testing.T) {
	st, r, _ := setup(t)
	fakeVoices(t)
	b := castBook(t, st)
	chars := r.characters(b, 0)
	if c := chars["lily"]; c == nil || c.Lines != 2 || c.Gender != "f" {
		t.Fatalf("lily = %+v", c)
	}
	if c := chars["alex"]; c == nil || c.Gender != "m" {
		t.Fatalf("alex = %+v", c)
	}
	// Auto voices: from the gender's pool, never the narrator's or System's.
	lily, alex := r.voiceFor(b, 1, "char:lily"), r.voiceFor(b, 1, "char:alex")
	if lily != "Cleo" && lily != "Dana" {
		t.Errorf("lily's auto voice = %s", lily)
	}
	if alex != "Ezra" && alex != "Finn" {
		t.Errorf("alex's auto voice = %s", alex)
	}
	s1, _ := r.Script(b, 1)
	// Narrator + System (default): nobody but the narrator speaks dialogue.
	for _, sg := range r.plan(b, s1, Policy{}).script.Segments {
		if strings.HasPrefix(sg.Speaker, charPrefix) {
			t.Fatalf("default mode cast a character: %+v", sg)
		}
	}
	r.Config.Cast = CastFull
	p := r.plan(b, s1, Policy{})
	var quote, tag bool
	for _, sg := range p.script.Segments {
		if sg.Speaker == "char:lily" && sg.Text == "Get out of my way" {
			quote = true
		}
		if sg.Speaker == "narrator" && strings.HasPrefix(sg.Text, "said Lily") {
			tag = true
		}
	}
	if !quote || !tag {
		t.Errorf("full cast: quote %v, tag %v in %+v", quote, tag, p.script.Segments)
	}
	// Recasting Lily changes chapter 1's key only (she isn't in chapter 2).
	s2, _ := r.Script(b, 2)
	k1, k2 := r.key(b, p), r.key(b, r.plan(b, s2, Policy{}))
	svc := NewService(st, r.Config)
	svc.SetEngine(r.Engine)
	defer svc.Close()
	if _, err := svc.SaveCast("cast", "lily", "Finn"); err != nil {
		t.Fatal(err)
	}
	if got := r.voiceFor(b, 1, "char:lily"); got != "Finn" {
		t.Errorf("lily after recast = %s", got)
	}
	if r.key(b, r.plan(b, s1, Policy{})) == k1 {
		t.Error("chapter 1's key didn't change when Lily was recast")
	}
	if r.key(b, r.plan(b, s2, Policy{})) != k2 {
		t.Error("chapter 2's key changed, but Lily doesn't speak there")
	}
	if _, err := svc.SaveCast("cast", "lily", "Nobody"); err == nil {
		t.Error("an unknown voice was accepted")
	}
	c, err := svc.GetCast("cast")
	if err != nil || len(c.Characters) != 2 || c.Characters[0].Key != "alex" || c.Characters[0].Lines != 3 {
		t.Fatalf("cast screen = %+v, %v", c, err)
	}
	if l := c.Characters[1]; l.Key != "lily" || l.Voice != "Finn" || l.Sample == "" {
		t.Errorf("lily on the cast screen = %+v", l)
	}
	// Narrator only: System lines go to the narrator too.
	r.Config.Cast = CastNarrator
	st2, r2, _ := setup(t)
	_ = st2
	r2.Config.Cast = CastNarrator
	b2, _ := r2.Store.Load("demo")
	s, _ := r2.Script(b2, 1)
	for _, sg := range r2.plan(b2, s, Policy{Boxes: BoxesFull}).script.Segments {
		if sg.Speaker == "system" {
			t.Fatalf("narrator-only mode left a System speaker: %+v", sg)
		}
	}
}
