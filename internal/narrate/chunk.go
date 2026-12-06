package narrate

import "strings"

// ChunkOptions shapes synthesis units.
type ChunkOptions struct {
	// Target is the length (in characters) short sentences are merged toward.
	// Kokoro sounds best at roughly 100-200 phonemes and worse under 10-20.
	Target int
	// Max is the longest text sent in one call. Kokoro has a hard
	// 510-phoneme cap; 380 characters stays well inside it.
	Max int
	// ShortMerge: a sentence shorter than this is merged with its neighbour.
	ShortMerge int
	// FirstClause splits the first sentence after a play or seek at a clause
	// boundary, so the first audio arrives quickly.
	FirstClause bool
	// FirstMax is the longest first piece when FirstClause is set.
	FirstMax int
}

// DefaultChunk is tuned for Kokoro; Phonon streams and doesn't need the
// first-clause split, but the same units work for it.
var DefaultChunk = ChunkOptions{Target: 200, Max: 380, ShortMerge: 40, FirstClause: true, FirstMax: 70}

// Unit is one call to a voice engine.
type Unit struct {
	// Segs are the segment IDs spoken in this unit, in order.
	Segs []int `json:"segs"`
	// Part and Parts are set when one long segment is split over several
	// units (1-based); both are 0 otherwise.
	Part    int    `json:"part,omitempty"`
	Parts   int    `json:"parts,omitempty"`
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
	// Weights are each segment's share of Text in characters, for placing
	// the highlight inside a merged unit.
	Weights []int `json:"weights"`
	// Pause is the silence after this unit.
	Pause Pause `json:"pause"`
}

// Units splits the script into synthesis units starting at segment from.
func Units(s *Script, from int, o ChunkOptions) []Unit {
	if o.Max <= 0 {
		o = DefaultChunk
	}
	var out []Unit
	for i := from; i >= 0 && i < len(s.Segments); i++ {
		seg := s.Segments[i]
		rs := []rune(seg.Spoken)
		pieces := splitLong(rs, o.Max)
		if len(out) == 0 && o.FirstClause && len(pieces) == 1 && len(rs) > o.FirstMax {
			want := len(rs) / 2
			if want > o.FirstMax {
				want = o.FirstMax
			}
			if cut := clauseCut(rs, want, 12); cut > 0 {
				pieces = append([]string{strings.TrimSpace(string(rs[:cut]))}, splitLong([]rune(strings.TrimSpace(string(rs[cut:]))), o.Max)...)
			}
		}
		if len(pieces) > 1 {
			for k, p := range pieces {
				u := Unit{Segs: []int{seg.ID}, Part: k + 1, Parts: len(pieces), Speaker: seg.Speaker, Text: p,
					Weights: []int{len([]rune(p))}, Pause: PauseClause}
				if k == len(pieces)-1 {
					u.Pause = seg.Pause
				}
				out = append(out, u)
			}
			continue
		}
		n := len(rs)
		if len(out) > 1 { // never grow the first unit: it decides time to first audio
			prev := &out[len(out)-1]
			pl := len([]rune(prev.Text))
			if prev.Parts == 0 && prev.Speaker == seg.Speaker && prev.Pause == PauseSentence &&
				(pl < o.ShortMerge || n < o.ShortMerge) && pl+1+n <= o.Target {
				prev.Segs = append(prev.Segs, seg.ID)
				prev.Text += " " + seg.Spoken
				prev.Weights = append(prev.Weights, n)
				prev.Pause = seg.Pause
				continue
			}
		}
		out = append(out, Unit{Segs: []int{seg.ID}, Speaker: seg.Speaker, Text: seg.Spoken, Weights: []int{n}, Pause: seg.Pause})
	}
	return out
}

// splitLong cuts text longer than max at clause punctuation, or failing
// that at spaces, into pieces no longer than max.
func splitLong(rs []rune, max int) []string {
	if len(rs) <= max {
		return []string{string(rs)}
	}
	cut := clauseCut(rs, len(rs)/2, 20)
	if cut < 0 {
		cut = wordCut(rs, len(rs)/2)
	}
	if cut < 0 {
		cut = len(rs) / 2
	}
	a := []rune(strings.TrimSpace(string(rs[:cut])))
	b := []rune(strings.TrimSpace(string(rs[cut:])))
	return append(splitLong(a, max), splitLong(b, max)...)
}
