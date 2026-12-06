package narrate

import (
	"strings"
	"testing"

	"novelarchiver/internal/narrate/normalize"
)

// voices builds a chapter and says who reads each piece, as full cast
// would: "Name: text" for a character, "-: text" for the narrator.
func voices(t *testing.T, html string) []string {
	t.Helper()
	s, err := Build(html, Options{Chapter: 1})
	if err != nil {
		t.Fatal(err)
	}
	who := Speakers(s)
	var out []string
	for _, seg := range s.Segments {
		names := who[seg.ID]
		parts := []Segment{seg}
		if names != nil {
			parts = SplitQuotedAs(seg, func(q int) string {
				if q < len(names) {
					return names[q]
				}
				return ""
			}, normalize.Options{})
		}
		for _, p := range parts {
			sp := p.Speaker
			if sp == SpeakerNarrator {
				sp = "-"
			}
			out = append(out, sp+": "+p.Text)
		}
	}
	return out
}

func TestQuoteVoices(t *testing.T) {
	cases := []struct {
		name, html string
		want       []string
	}{
		{"a quote of two sentences stays one voice",
			`<p>Leila looked away. “I am going to the hospital. So don't come looking for me.”</p>`,
			[]string{"-: Leila looked away.", "Leila: I am going to the hospital.", "Leila: So don't come looking for me."}},
		{"straight quotes, tag after the second sentence",
			`<p>"I am going to the hospital. So don't come looking for me," Leila said.</p>`,
			[]string{"Leila: I am going to the hospital.", "Leila: So don't come looking for me", "-: Leila said."}},
		{"exclamation inside the quote, tag in the middle",
			`<p>"Wait! Don't go," said Leila. "Please. I need you."</p>`,
			[]string{"Leila: Wait!", "Leila: Don't go", "-: said Leila.", "Leila: Please.", "Leila: I need you."}},
		{"two speakers in one paragraph",
			`<p>“Go,” said Alex. Clara shook her head. “No.”</p>`,
			[]string{"Alex: Go", "-: said Alex.", "-: Clara shook her head.", "Clara: No."}},
		{"a tag in the middle of a sentence",
			`<p>“I know,” Leila said, “but it's late.”</p>`,
			[]string{"Leila: I know", "-: Leila said", "Leila: but it's late."}},
		{"a beat right after the quote",
			`<p>“Get out!” Alex slammed the door.</p>`,
			[]string{"Alex: Get out!", "-: Alex slammed the door."}},
		{"untagged quote before the tagged one",
			`<p>“Fine.” A pause. “Then go,” said Alex.</p>`,
			[]string{"Alex: Fine.", "-: A pause.", "Alex: Then go", "-: said Alex."}},
		{"a speech over three paragraphs keeps its speaker",
			`<p>“This goes on,” Leila said. “And on.</p><p>“Into a second paragraph.</p><p>“And ends here.”</p><p>“Who's next?”</p>`,
			[]string{"Leila: This goes on", "-: Leila said.", "Leila: And on.", "Leila: Into a second paragraph.", "Leila: And ends here.", "-: “Who's next?”"}},
		{"an unclosed quote ends with its paragraph",
			`<p>Leila said, “I am going. So don't follow.</p><p>Alex sighed. Then he left.</p>`,
			[]string{"-: Leila said", "Leila: I am going.", "Leila: So don't follow.", "-: Alex sighed.", "-: Then he left."}},
		{"the opening mark left out",
			`<p>Go away now," Leila said.</p>`,
			[]string{"Leila: Go away now", "-: Leila said."}},
		{"single quotes, with apostrophes inside",
			`<p>‘I don’t know. Ask ‘em yourself,’ said Leila.</p>`,
			[]string{"Leila: I don’t know.", "Leila: Ask ‘em yourself", "-: said Leila."}},
		{"Japanese brackets",
			`<p>「I am going. Don't come,」 said Leila.</p>`,
			[]string{"Leila: I am going.", "Leila: Don't come", "-: said Leila."}},
		{"a quote inside a quote",
			`<p>“He told me ‘run’ and left,” said Leila.</p>`,
			[]string{"Leila: He told me ‘run’ and left", "-: said Leila."}},
		{"inches are not quote marks",
			`<p>He was 5'11" tall. "Hello," Leila said.</p>`,
			[]string{"-: He was 5'11\" tall.", "Leila: Hello", "-: Leila said."}},
		{"mixed curly and straight marks",
			`<p>“Hello," Leila said.</p>`,
			[]string{"Leila: Hello", "-: Leila said."}},
		{"an odd number of straight quotes",
			`<p>"Wait, she said. "Go now," Leila said.</p>`,
			[]string{"Leila: Wait, she said.", "Leila: Go now", "-: Leila said."}},
		{"scare quotes are the narrator's",
			`<p>Alex looked at the so-called “hero” and laughed.</p>`,
			[]string{"-: Alex looked at the so-called “hero” and laughed."}},
		{"a pronoun tag on its own stays with the narrator",
			`<p>“Fine,” he said.</p><p>“Where to?”</p>`,
			[]string{"-: “Fine,” he said.", "-: “Where to?”"}},
		{"a sentence leading into the quote is not a beat",
			`<p>Alex pointed at the sign that read “Closed for good.”</p>`,
			[]string{"-: Alex pointed at the sign that read “Closed for good.”"}},
	}
	for _, c := range cases {
		got := voices(t, c.html)
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s\n got: %q\nwant: %q", c.name, got, c.want)
		}
	}
}

func TestQuoteSpans(t *testing.T) {
	cases := []struct {
		in   string
		want string // ^ under quoted runes
		open bool
	}{
		{`a “b. c” d`, `  ^^^^^^  `, false},
		{`"a" "b"`, `^^^ ^^^`, false},
		{`x "a`, `  ^^`, true},
		{`don’t ‘go’`, `      ^^^^`, false},
		{`12" ruler`, `         `, false},
		{`「a」 b`, `^^^  `, false},
		{`«a» b`, `^^^  `, false},
	}
	for _, c := range cases {
		m, open := quoteSpans([]rune(c.in))
		var b strings.Builder
		for _, q := range m {
			if q {
				b.WriteByte('^')
			} else {
				b.WriteByte(' ')
			}
		}
		if b.String() != c.want || open != c.open {
			t.Errorf("%q: %q open=%v, want %q open=%v", c.in, b.String(), open, c.want, c.open)
		}
	}
}
