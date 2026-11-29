package narrate

import (
	"testing"

	"novelarchiver/internal/narrate/normalize"
)

func TestAttribute(t *testing.T) {
	html := `<p>"Get out," said Alex.</p>` +
		`<p>"Make me," Lily said, folding her arms. "You can't."</p>` +
		`<p>Lady Ethea frowned. "That's enough."</p>` +
		`<p>Soren Valmere said, "We leave at dawn."</p>` +
		`<p>"Fine," he said.</p>` +
		`<p>"Where to?"</p>` +
		`<p>Don't move. "Stay there."</p>` +
		`<p>Hold on a second. "Wait."</p>` +
		`<p>The door creaked. It was late.</p>`
	s, err := Build(html, Options{Chapter: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := Attribute(s)
	want := map[string]string{
		`"Get out," said Alex.`:                   "Alex",
		`"You can't."`:                            "Lily",
		`"That's enough."`:                        "Ethea",
		`Soren Valmere said, "We leave at dawn."`: "Soren Valmere",
		`"Make me," Lily said, folding her arms.`: "Lily",
	}
	for _, seg := range s.Segments {
		if w, ok := want[seg.Text]; ok {
			if got[seg.ID] != w {
				t.Errorf("%q: speaker %q, want %q", seg.Text, got[seg.ID], w)
			}
			delete(want, seg.Text)
		}
		if seg.Text == `"Fine," he said.` || seg.Text == `"Where to?"` || seg.Text == `"Stay there."` || seg.Text == `"Wait."` {
			if got[seg.ID] != "" {
				t.Errorf("%q: attributed to %q; pronouns and untagged lines stay with the narrator", seg.Text, got[seg.ID])
			}
		}
	}
	for text := range want {
		t.Errorf("segment %q not found in %+v", text, s.Segments)
	}
}

func TestSplitQuoted(t *testing.T) {
	s, _ := Build(`<p>"Get out," said Alex, slamming the door.</p>`, Options{Chapter: 1})
	var seg Segment
	for _, sg := range s.Segments {
		if HasQuote(sg) {
			seg = sg
		}
	}
	parts := SplitQuoted(seg, "char:alex", normalize.Options{})
	if len(parts) != 2 {
		t.Fatalf("parts = %+v", parts)
	}
	if parts[0].Speaker != "char:alex" || parts[0].Text != "Get out" || parts[0].Pause != PauseClause {
		t.Errorf("quote part = %+v", parts[0])
	}
	if parts[1].Speaker != SpeakerNarrator || parts[1].Text != "said Alex, slamming the door." || parts[1].Pause != seg.Pause {
		t.Errorf("tag part = %+v", parts[1])
	}
	if parts[0].ID != seg.ID || parts[1].ID != seg.ID {
		t.Errorf("ids/offsets: %+v / %+v (seg %d at %d)", parts[0], parts[1], seg.ID, seg.Start)
	}
}
