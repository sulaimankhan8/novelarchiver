package narrate

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"novelarchiver/internal/narrate/normalize"
)

// Casting (Phase 5): who speaks each quote. Rules only, for explicit tags
// and beats in the same paragraph:
//
//	"Get out," said Alex.              tag after the quote
//	"Get out," Alex said.
//	Alex said, "Get out."              tag before it
//	Alex frowned. "Get out."           an action beat by a named character
//	"Get out!" Alex slammed the door.  a beat right after it
//	"Fine." ... "Then go," said Alex.  an untagged quote: the paragraph's speaker
//
// Each quote is decided on its own, so `"Go," said Alex. Clara shook her
// head. "No."` gives "No." to Clara. A speech that runs over several
// paragraphs (left open, the next paragraph opening again) keeps its
// speaker. Pronouns ("he said") and untagged back-and-forth stay with the
// narrator: a wrong voice is worse than the narrator's.

var speechVerbs = `said|says|asked|asks|replied|answered|shouted|yelled|screamed|whispered|muttered|murmured|cried|called|added|continued|began|exclaimed|snapped|growled|hissed|sighed|laughed|chuckled|explained|insisted|admitted|declared|demanded|protested|remarked|retorted|responded|stated|told|warned|mumbled|groaned|pleaded|ordered|commanded|announced|interrupted|spoke|repeated|whimpered|roared|barked|grumbled|sneered|scoffed|smirked|teased|joked|agreed|offered|suggested|wondered|breathed|gasped|stammered|stuttered|blurted|noted|observed|mused|corrected|confirmed`

// A name: one to three capitalised words ("Alex", "Soren Valmere").
const nameRe = `(\p{Lu}[\p{L}'’\-]+(?:\s+\p{Lu}[\p{L}'’\-]+){0,2})`

var (
	tagAfterVerbName = regexp.MustCompile(`^[\s,–—-]*(?:` + speechVerbs + `)\s+` + nameRe)
	tagAfterNameVerb = regexp.MustCompile(`^[\s,–—-]*` + nameRe + `\s+(?:` + speechVerbs + `)\b`)
	// "Alex said," / "Alex said quietly," / "Alex said": words between the
	// verb and the quote end in a comma or colon (not "Alex said the
	// so-called").
	tagBefore = regexp.MustCompile(nameRe + `\s+(?:` + speechVerbs + `)(?:\s*[,:]?|\b[^"“”‘’]{0,40}[,:])\s*$`)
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

// HasQuote reports whether a segment has quoted words in it (dialogue,
// whatever its Kind: `"Go," said Alex.` is mostly tag, so it's prose).
func HasQuote(seg Segment) bool {
	return (seg.Kind == KindDialogue || seg.Kind == KindProse) && len(quoteRuns(seg)) > 0
}

// piece is a stretch of a paragraph: a quote, or the narration between.
type piece struct {
	seg   int // index into Script.Segments
	run   int // which quote of the segment (quotes only)
	quote bool
	text  string
}

// paragraphPieces cuts a paragraph's segments into quotes and narration,
// in reading order.
func paragraphPieces(s *Script, idx []int) []piece {
	var out []piece
	narr := func(i int, t string) {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, piece{seg: i, text: t})
		}
	}
	for _, i := range idx {
		rs := []rune(s.Segments[i].Text)
		at := 0
		for k, r := range quoteRuns(s.Segments[i]) {
			narr(i, string(rs[at:r[0]]))
			out = append(out, piece{seg: i, run: k, quote: true, text: string(rs[r[0]:r[1]])})
			at = r[1]
		}
		narr(i, string(rs[at:]))
	}
	return out
}

// Speakers names the speaker of every quote it can: segment ID -> one
// name per quote in the segment, in order ("" = the narrator reads it).
// Names are as written, without titles.
func Speakers(s *Script) map[int][]string {
	out := map[int][]string{}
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
	carry := "" // the speaker of a speech left open in the last paragraph
	for _, blk := range order {
		idx := byBlock[blk]
		ps := paragraphPieces(s, idx)
		names := make([]string, len(ps))
		first := -1 // the first quote with a name of its own
		speech := make([]bool, len(ps))
		for j, p := range ps {
			if !p.quote {
				continue
			}
			if speech[j] = isSpeech(ps, j); !speech[j] {
				continue // the so-called "hero": the narrator's words
			}
			names[j] = ownSpeaker(ps, j)
			if names[j] != "" && first < 0 {
				first = j
			}
		}
		// A speech carried over from the last paragraph keeps its speaker
		// until someone else is named; otherwise quotes before the first
		// named one are that speaker's ("Fine." ... "Then go," said Alex.).
		cur := ""
		if carry != "" && len(ps) > 0 && ps[0].quote {
			cur = carry
		} else if first >= 0 {
			cur = names[first]
		}
		for j, p := range ps {
			if !p.quote {
				continue
			}
			if !speech[j] {
				names[j] = ""
			} else if names[j] != "" {
				cur = names[j]
			} else {
				names[j] = cur
			}
			seg := s.Segments[p.seg]
			if out[seg.ID] == nil {
				out[seg.ID] = make([]string, len(quoteRuns(seg)))
			}
			out[seg.ID][p.run] = names[j]
		}
		carry = ""
		if s.Segments[idx[len(idx)-1]].QuoteOpen {
			carry = cur
		}
	}
	for id, v := range out {
		named := false
		for _, n := range v {
			named = named || n != ""
		}
		if !named {
			delete(out, id)
		}
	}
	return out
}

// ownSpeaker finds a name for quote j from the narration right around it:
// a tag after it, a tag or beat before it, or a beat after it.
func ownSpeaker(ps []piece, j int) string {
	var before, after string
	if j > 0 && !ps[j-1].quote {
		before = ps[j-1].text
	}
	if j+1 < len(ps) && !ps[j+1].quote {
		after = ps[j+1].text
	}
	if n := tagName(after, before); n != "" {
		return n
	}
	// A beat before is a whole sentence or clause ("Alex frowned."), not
	// the start of one running into the quote ("Alex looked at the").
	if m := beatStart.FindStringSubmatch(before); m != nil && pastTense(m[2]) && endsClause(before) {
		if n := CleanName(m[1]); n != "" {
			return n
		}
	}
	if m := beatStart.FindStringSubmatch(after); m != nil && pastTense(m[2]) {
		return CleanName(m[1])
	}
	return ""
}

// isSpeech tells spoken words from quote marks around a name or a sneer
// (the so-called "hero"): speech ends in punctuation inside its marks, or
// runs to more than a few words, or is followed by punctuation (British
// style: "Go", he said).
func isSpeech(ps []piece, j int) bool {
	t := strings.TrimSpace(strings.Trim(ps[j].text, `"“”‘’「」『』«»„ `))
	rs := []rune(t)
	if len(rs) == 0 {
		return false
	}
	if strings.ContainsRune(",.!?…—–-~;:", rs[len(rs)-1]) || len(strings.Fields(t)) > 4 {
		return true
	}
	if j+1 >= len(ps) || ps[j+1].quote || ps[j+1].seg != ps[j].seg {
		return true // the quote ends its sentence
	}
	next := []rune(ps[j+1].text)
	return strings.ContainsRune(",.!?;:", next[0])
}

func endsClause(t string) bool {
	rs := []rune(strings.TrimSpace(t))
	return len(rs) > 0 && strings.ContainsRune(".!?…:,—–-", rs[len(rs)-1])
}

// Attribute names the speaker of each segment with dialogue in it that it
// can (segment ID -> the first named speaker of its quotes).
func Attribute(s *Script) map[int]string {
	out := map[int]string{}
	for id, v := range Speakers(s) {
		for _, n := range v {
			if n != "" {
				out[id] = n
				break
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

// quoteTrim is cut from the ends of a piece: the marks themselves and the
// commas and dashes that join a quote to its tag.
const quoteTrim = "\"“”‘’「」『』«»„,–—- "

// SplitQuoted cuts a dialogue segment into its quoted parts (the
// character's) and the rest (the narrator's: tags, beats), each spoken on
// its own. Every piece keeps the segment's ID, so the whole sentence is
// highlighted while any of it is read. Pieces with nothing to say are
// dropped; a segment with no quotes comes back as it is.
func SplitQuoted(seg Segment, speaker string, o normalize.Options) []Segment {
	return SplitQuotedAs(seg, func(int) string { return speaker }, o)
}

// SplitQuotedAs is SplitQuoted with a speaker for each quote of the
// segment, by its index ("" = the narrator reads it).
func SplitQuotedAs(seg Segment, speaker func(quote int) string, o normalize.Options) []Segment {
	rs := []rune(seg.Text)
	type run struct {
		a, b   int
		quoted bool
		n      int
	}
	var runs []run
	at := 0
	for k, q := range quoteRuns(seg) {
		if q[0] > at {
			runs = append(runs, run{a: at, b: q[0]})
		}
		runs = append(runs, run{a: q[0], b: q[1], quoted: true, n: k})
		at = q[1]
	}
	if at < len(rs) {
		runs = append(runs, run{a: at, b: len(rs)})
	}
	var out []Segment
	for _, r := range runs {
		t := strings.TrimSpace(strings.Trim(string(rs[r.a:r.b]), quoteTrim))
		if !strings.ContainsFunc(t, unicode.IsLetter) && !strings.ContainsFunc(t, unicode.IsDigit) {
			continue
		}
		sp := normalize.Text(t, o)
		if sp == "" {
			continue
		}
		p := seg
		p.Text, p.Spoken, p.Quotes, p.QuoteOpen = t, sp, nil, false
		p.Start = seg.Start + len(utf16.Encode(rs[:r.a]))
		p.End = seg.Start + len(utf16.Encode(rs[:r.b]))
		p.Kind, p.Speaker = KindProse, SpeakerNarrator
		if r.quoted {
			p.Kind = KindDialogue
			if who := speaker(r.n); who != "" {
				p.Speaker = who
			}
			p.Quotes = [][2]int{{0, len([]rune(t))}}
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
