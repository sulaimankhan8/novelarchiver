package listen

import (
	"context"
	"testing"

	"novelarchiver/internal/library"
)

func TestPronunciationOnlyTouchesChaptersWithTheTerm(t *testing.T) {
	st, r, eng := setup(t)
	b, _ := st.Load("demo")
	b.Chapters = append(b.Chapters, library.Chapter{Number: 2, Title: "Chapter 2", State: library.StateOK})
	_ = st.Save(b)
	_ = st.WriteChapter("demo", 2, `<p>Xiao Feng walked in. Xiao Feng sat down. Then Xiao Feng smiled at the window.</p><p>Xiao Feng left.</p>`)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	for _, ch := range []int{1, 2} {
		if _, err := s.r.Render(context.Background(), "demo", ch, nil); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.GetPronunciations("demo")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range p.Review {
		if c.Term == "Xiao Feng" || c.Term == "Xiao" || c.Term == "Feng" {
			found = true
		}
	}
	if !found {
		t.Errorf("Xiao Feng not suggested for review: %+v", p.Review)
	}
	if _, err := s.SavePronunciation("demo", "Xiao", "Shyow"); err != nil {
		t.Fatal(err)
	}
	if s.r.Fresh("demo", 2) {
		t.Error("chapter 2 (has Xiao) still fresh after the respelling")
	}
	if !s.r.Fresh("demo", 1) {
		t.Error("chapter 1 (no Xiao) went stale")
	}
	// Removing it brings chapter 2's old key back.
	if got, _ := s.SavePronunciation("demo", "Xiao", ""); len(got.Entries) != 0 {
		t.Errorf("entries after removal: %+v", got.Entries)
	}
	if !s.r.Fresh("demo", 2) {
		t.Error("chapter 2 not fresh again after removing the respelling")
	}
	if _, err := s.SavePronunciation("demo", "", "x"); err == nil {
		t.Error("an empty term was accepted")
	}
}

// A name with a pronunciation is never spelled out, so a shouted "KAI" gets
// it too, in the narration and in a quote cut out for full cast.
func TestShoutedNameKeepsItsPronunciation(t *testing.T) {
	st, r, eng := setup(t)
	_ = st.WriteChapter("demo", 1, `<p>"Where is KAI now?" Leila said.</p>`)
	s := NewService(st, r.Config)
	s.SetEngine(eng)
	defer s.Close()
	s.r.Config.Cast = CastFull
	said := func() string {
		b, _ := st.Load("demo")
		script, err := s.r.Script(b, 1)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, sg := range s.r.plan(b, script, Policy{}).script.Segments {
			if sg.Speaker == charPrefix+"leila" {
				out += s.r.glossaryFor("demo").Respell(sg.Spoken)
			}
		}
		return out
	}
	if got := said(); got != "Where is K A I now?" {
		t.Errorf("without a pronunciation: %q", got)
	}
	if _, err := s.SavePronunciation("demo", "Kai", "kye"); err != nil {
		t.Fatal(err)
	}
	if got := said(); got != "Where is kye now?" {
		t.Errorf("with one: %q", got)
	}
}
