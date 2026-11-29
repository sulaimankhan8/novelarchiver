package listen

import (
	"context"
	"strings"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
)

// policyBook writes two chapters: both have a status sheet for Alex (one
// stat rises in chapter 2), a long quest box, and the same Patreon note.
func policyBook(t *testing.T, st *library.Store) *library.Book {
	t.Helper()
	sheet := func(str, luck int) string {
		return `<p>******</p><p>Alex Stratos</p><p>Age: 17</p><p>Strength - ` + itoa(str) + `</p><p>Luck - ` + itoa(luck) + `</p><p>Agility - 5</p><p>******</p>`
	}
	quest := `<div class="sys"><p>[Quest: Clear the Dungeon]</p><p>Goal: defeat the boss.</p><p>Time: 3 days.</p><p>Reward: 100 gold.</p><p>Bonus: a rare sword.</p><p>Failure: lose a level.</p></div>`
	note := `<p>TL Note: Support me on Patreon for ten advance chapters and early access to new series!</p>`
	ch := func(n, str int) string {
		return `<h1>Chapter ` + itoa(n) + `</h1><p>Alex woke up early and stretched for a while.</p>` + sheet(str, 3) +
			`<p>He grinned at the numbers floating in the air.</p>` + quest + `<p>Then he walked into the city.</p>` + note
	}
	b := &library.Book{Slug: "pol", Title: "Policy", Chapters: []library.Chapter{
		{Number: 1, Title: "Chapter 1", State: library.StateOK}, {Number: 2, Title: "Chapter 2", State: library.StateOK}}}
	if err := st.Save(b); err != nil {
		t.Fatal(err)
	}
	_ = st.WriteChapter("pol", 1, ch(1, 1))
	_ = st.WriteChapter("pol", 2, ch(2, 2))
	return b
}

func spokenTexts(p planned) []string {
	var out []string
	for _, s := range p.script.Segments {
		out = append(out, s.Text)
	}
	return out
}

func has(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestPolicyDefaults(t *testing.T) {
	st, r, _ := setup(t)
	b := policyBook(t, st)
	s1, err := r.Script(b, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(s1.Boxes) < 2 {
		t.Fatalf("boxes found: %+v", s1.Boxes)
	}
	// Chapter 1: the first sheet for Alex: its first 4 lines, then a chime.
	p1 := r.plan(b, s1, Policy{})
	t1 := spokenTexts(p1)
	if !has(t1, "Alex Stratos") || !has(t1, "Luck - 3") || has(t1, "Agility") {
		t.Errorf("first sheet: %q", t1)
	}
	// The long quest box: its first line and a chime.
	if !has(t1, "[Quest: Clear the Dungeon]") || has(t1, "Reward") {
		t.Errorf("quest box: %q", t1)
	}
	if len(p1.chimes) < 2 {
		t.Errorf("chimes in chapter 1: %v", p1.chimes)
	}
	if !has(t1, "Patreon") {
		t.Error("chapter 1's note isn't a repeat yet, so it's read")
	}
	// Chapter 2: only what changed on the sheet (and its name), and the
	// repeated Patreon note is skipped.
	s2, _ := r.Script(b, 2)
	t2 := spokenTexts(r.plan(b, s2, Policy{}))
	if !has(t2, "Strength - 2") || !has(t2, "Alex Stratos") || has(t2, "Age: 17") || has(t2, "Luck - 3") {
		t.Errorf("changed sheet: %q", t2)
	}
	if has(t2, "Patreon") {
		t.Error("the repeated note was read")
	}
	if !has(t2, "walked into the city") {
		t.Error("prose dropped")
	}
}

func TestBracketedSheetLines(t *testing.T) {
	sh := parseSheet([]narrate.Segment{{Text: "Name: Ethea Morvain"}, {Text: "[Age: 21]"}, {Text: "【Rank: 7th Circle】"}})
	if sh.name != "ethea morvain" || sh.values["age"] != "21" || sh.values["rank"] != "7th Circle" {
		t.Errorf("sheet = %+v", sh)
	}
}

func TestPolicyModes(t *testing.T) {
	st, r, _ := setup(t)
	b := policyBook(t, st)
	s2, _ := r.Script(b, 2)
	full := spokenTexts(r.plan(b, s2, Policy{Boxes: BoxesFull, Notes: NotesRead}))
	if !has(full, "Agility - 5") || !has(full, "Failure: lose a level") || !has(full, "Patreon") {
		t.Errorf("full: %q", full)
	}
	skip := r.plan(b, s2, Policy{Boxes: BoxesSkip, Notes: NotesSkip})
	ts := spokenTexts(skip)
	if has(ts, "Strength") || has(ts, "Quest") || has(ts, "Patreon") || len(skip.chimes) < 2 {
		t.Errorf("skip: %q chimes %v", ts, skip.chimes)
	}
	end := spokenTexts(r.plan(b, s2, Policy{Boxes: BoxesFirst, Notes: NotesEnd}))
	if !strings.Contains(end[len(end)-1], "Patreon") || has(end, "Strength - 2") {
		t.Errorf("first line, notes at the end: %q", end)
	}
	if off := r.plan(b, s2, Policy{Boxes: BoxesSkip, Chime: ChimeOff}); len(off.chimes) != 0 {
		t.Errorf("chime off still chimes: %v", off.chimes)
	}
}

func TestPolicyRendersChimesAndKeys(t *testing.T) {
	st, r, _ := setup(t)
	policyBook(t, st)
	r.Config.Policy = Policy{Boxes: BoxesSkip}
	ch, err := r.Render(context.Background(), "pol", 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Skipped lines aren't in the timing map.
	b, _ := st.Load("pol")
	s, _ := r.Script(b, 2)
	inBox := map[int]bool{}
	for _, sg := range s.Segments {
		if sg.Box > 0 {
			inBox[sg.ID] = true
		}
	}
	for _, bl := range ch.Blocks {
		for _, sg := range bl.Segs {
			if inBox[sg.ID] {
				t.Errorf("segment %d of a skipped box has timing", sg.ID)
			}
		}
	}
	if !r.Fresh("pol", 2) {
		t.Fatal("fresh right after rendering")
	}
	// A different policy makes it stale; a pronunciation of a term not in
	// the chapter doesn't.
	r.SetConfig(Config{Roles: r.Config.Roles, SystemPreset: r.Config.SystemPreset, Policy: Policy{Boxes: BoxesFull}})
	if r.Fresh("pol", 2) {
		t.Error("policy change kept it fresh")
	}
	if c := Chime(ChimeGame, 24000); len(c) == 0 || len(c) > 24000*3/10 {
		t.Errorf("game chime is %d samples", len(c))
	}
	_ = narrate.KindNote
}
