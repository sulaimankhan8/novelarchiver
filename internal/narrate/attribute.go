package narrate

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"novelarchiver/internal/narrate/normalize"
)

// Casting (Phase 5): who speaks each line of dialogue. Rules only, for
// explicit tags and beats in the same paragraph:
//
//	"Get out," said Alex.            tag after the quote
//	"Get out," Alex said.
//	Alex said, "Get out."            tag before it
//	Alex frowned. "Get out."         an action beat by a named character
//	"Fine." ... "Then go."           more quotes in the paragraph: same speaker
//
// Pronouns ("he said") and untagged back-and-forth stay with the narrator:
// a wrong voice is worse than the narrator's.

var speechVerbs = `said|says|asked|asks|replied|answered|shouted|yelled|screamed|whispered|muttered|murmured|cried|called|added|continued|began|exclaimed|snapped|growled|hissed|sighed|laughed|chuckled|explained|insisted|admitted|declared|demanded|protested|remarked|retorted|responded|stated|told|warned|mumbled|groaned|pleaded|ordered|commanded|announced|interrupted|spoke|repeated|whimpered|roared|barked|grumbled|sneered|scoffed|smirked|teased|joked|agreed|offered|suggested|wondered|breathed|gasped|stammered|stuttered|blurted|noted|observed|mused|corrected|confirmed`

// A name: one to three capitalised words ("Alex", "Soren Valmere").
const nameRe = `(\p{Lu}[\p{L}'’\-]+(?:\s+\p{Lu}[\p{L}'’\-]+){0,2})`

var (
	tagAfterVerbName = regexp.MustCompile(`^[\s,–—-]*(?:` + speechVerbs + `)\s+` + nameRe)
	tagAfterNameVerb = regexp.MustCompile(`^[\s,–—-]*` + nameRe + `\s+(?:` + speechVerbs + `)\b`)
	tagBefore        = regexp.MustCompile(nameRe + `\s+(?:` + speechVerbs + `)\b[^"“”]{0,40}[,:]?\s*$`)
	// A beat is a name and a past-tense verb: "Soren frowned.", "Clara
	// turned to him." ("Don't move." and "Hold on." aren't people.)
	beatStart = regexp.MustCompile(`^` + nameRe + `\s+(\p{Ll}+)`)
)

// notNames are capitalised words that start sentences but aren't people.
var notNames = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`I He She They We You It This That These Those There Then The A An His Her Their Our My Your
		Its What Who Why How When Where Yes No Oh Ah Well But And So Or If As At In On Of For With From By To Not Just Still
		Even Now Once After Before Again Everyone Someone Nobody Everybody Something Nothing System Status Quest`) {
		m[w] = true
	}
	return m
}()

var irregularPast = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`said shook stood sat took gave held felt saw ran came went let put made kept spoke rose
		threw drew grew bit broke caught left met raised fell knew thought told found began brought bought led
		heard hid hit hung lay lit lost meant paid read rode rang sent set shot shut sang slept slid spun stole
		struck swore swept swung taught tore understood woke won wore wrote froze`) {
		irregularPast[w] = true
	}
}

func pastTense(w string) bool {
	return strings.HasSuffix(w, "ed") || irregularPast[w]
}

// titleWords are dropped from the front of a name ("Lady Ethea" -> Ethea).
var titleWords = map[string]bool{"Mr": true, "Mrs": true, "Ms": true, "Miss": true, "Dr": true, "Sir": true, "Lady": true,
	"Lord": true, "Master": true, "Young": true, "Old": true, "Elder": true, "Brother": true, "Sister": true,
	"Uncle": true, "Aunt": true, "Princess": true, "Prince": true, "King": true, "Queen": true, "Captain": true,
	"Officer": true, "Detective": true, "Agent": true, "Commander": true, "General": true, "Instructor": true,
	"Professor": true, "Doctor": true, "Teacher": true, "Chief": true, "Director": true, "Manager": true,
	"Senior": true, "Junior": true, "Madam": true, "Duke": true, "Duchess": true, "Count": true, "Baron": true,
	"Saint": true, "Sergeant": true, "Lieutenant": true, "Major": true, "Colonel": true, "Guildmaster": true,
	"City": true, "Grand": true, "High": true, "Vice": true}

// CleanName returns a speaker name without a leading title, or "" if it
// isn't a name at all.
func CleanName(n string) string {
	words := strings.Fields(strings.NewReplacer("’", "'").Replace(n))
	for len(words) > 1 && titleWords[strings.TrimSuffix(words[0], ".")] {
		words = words[1:]
	}
	if len(words) == 0 || notNames[words[0]] {
		return ""
	}
	for _, w := range words {
		if strings.Contains(w, "n't") || strings.Contains(w, "'ll") || strings.Contains(w, "'re") {
			return "" // "Don't", "We'll"
		}
	}
	// Possessives aren't speakers: "Alex's sword".
	last := words[len(words)-1]
	if strings.HasSuffix(last, "'s") {
		return ""
	}
	return strings.Join(words, " ")
}

// splitQuote returns the text before the first quote and after the last
// one in a sentence ("" when it has no quotes).
func splitQuote(t string) (before, after string, ok bool) {
	rs := []rune(t)
	m := quoteMask(rs)
	first, last := -1, -1
	for i := range rs {
		if m[i] {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return "", "", false
	}
	return string(rs[:first]), string(rs[last+1:]), true
}

// HasQuote reports whether a segment has quoted words in it (dialogue,
// whatever its Kind: `"Go," said Alex.` is mostly tag, so it's prose).
func HasQuote(seg Segment) bool {
	_, _, ok := splitQuote(seg.Text)
	return ok && (seg.Kind == KindDialogue || seg.Kind == KindProse)
}

// Attribute names the speaker of each segment with dialogue in it that it
// can (segment ID -> name as written, without titles).
func Attribute(s *Script) map[int]string {
	out := map[int]string{}
	byBlock := map[int][]int{}
	var order []int
	for i, seg := range s.Segments {
		if seg.Kind != KindDialogue && seg.Kind != KindProse {
			continue
		}
		if _, ok := byBlock[seg.Block]; !ok {
			order = append(order, seg.Block)
		}
		byBlock[seg.Block] = append(byBlock[seg.Block], i)
	}
	for _, blk := range order {
		idx := byBlock[blk]
		speaker := ""
		// A tag anywhere in the paragraph names its speaker: first pass.
		for k, i := range idx {
			seg := s.Segments[i]
			if !HasQuote(seg) {
				continue
			}
			before, after, _ := splitQuote(seg.Text)
			name := tagName(after, before)
			if name == "" && k+1 < len(idx) && !HasQuote(s.Segments[idx[k+1]]) {
				name = tagName(s.Segments[idx[k+1]].Text, "")
			}
			if name == "" && k > 0 && !HasQuote(s.Segments[idx[k-1]]) {
				prev := s.Segments[idx[k-1]].Text
				if m := tagBefore.FindStringSubmatch(prev); m != nil {
					name = CleanName(m[1])
				} else if m := beatStart.FindStringSubmatch(prev); m != nil && pastTense(m[2]) {
					name = CleanName(m[1])
				}
			}
			if name != "" {
				speaker = name
				break
			}
		}
		if speaker == "" {
			continue
		}
		// One speaker per paragraph: novels start a new paragraph for a new
		// speaker.
		for _, i := range idx {
			if HasQuote(s.Segments[i]) {
				out[s.Segments[i].ID] = speaker
			}
		}
	}
	return out
}

// tagName finds a speaker in the text after a quote ("said Alex", "Alex
// said"), or else before it ("Alex said,").
func tagName(after, before string) string {
	if m := tagAfterVerbName.FindStringSubmatch(after); m != nil {
		if n := CleanName(m[1]); n != "" {
			return n
		}
	}
	if m := tagAfterNameVerb.FindStringSubmatch(after); m != nil {
		if n := CleanName(m[1]); n != "" {
			return n
		}
	}
	if m := tagBefore.FindStringSubmatch(before); m != nil {
		return CleanName(m[1])
	}
	return ""
}

// SplitQuoted cuts a dialogue segment into its quoted parts (the
// character's) and the rest (the narrator's: tags, beats), each spoken on
// its own. Every piece keeps the segment's ID, so the whole sentence is
// highlighted while any of it is read. Pieces with nothing to say are
// dropped; a segment with no quotes comes back as it is.
func SplitQuoted(seg Segment, speaker string, o normalize.Options) []Segment {
	rs := []rune(seg.Text)
	m := quoteMask(rs)
	type run struct {
		a, b   int
		quoted bool
	}
	var runs []run
	for i := range rs {
		if len(runs) == 0 || runs[len(runs)-1].quoted != m[i] {
			runs = append(runs, run{a: i, b: i + 1, quoted: m[i]})
		} else {
			runs[len(runs)-1].b = i + 1
		}
	}
	var out []Segment
	for _, r := range runs {
		t := strings.TrimSpace(strings.Trim(string(rs[r.a:r.b]), `"“”,–—- `))
		if !strings.ContainsFunc(t, unicode.IsLetter) && !strings.ContainsFunc(t, unicode.IsDigit) {
			continue
		}
		sp := normalize.Text(t, o)
		if sp == "" {
			continue
		}
		p := seg
		p.Text, p.Spoken = t, sp
		p.Start = seg.Start + len(utf16.Encode(rs[:r.a]))
		p.End = seg.Start + len(utf16.Encode(rs[:r.b]))
		if r.quoted {
			p.Kind, p.Speaker = KindDialogue, speaker
		} else {
			p.Kind, p.Speaker = KindProse, SpeakerNarrator
		}
		p.Pause = PauseClause
		out = append(out, p)
	}
	if len(out) == 0 {
		return []Segment{seg}
	}
	out[len(out)-1].Pause = seg.Pause
	return out
}
