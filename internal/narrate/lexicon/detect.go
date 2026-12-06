package lexicon

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Candidate is a word the narrator may say wrong: a name, a place, a
// romanised term. The pronunciation screen pre-fills these for review.
type Candidate struct {
	Term    string `json:"term"`
	Count   int    `json:"count"`
	Kind    string `json:"kind"`              // "pinyin", "name"
	Respell string `json:"respell,omitempty"` // a first-draft respelling, if one can be made
	Example string `json:"example,omitempty"` // a sentence it appears in
}

// DetectOptions tunes Detect.
type DetectOptions struct {
	// Known reports words the voice already says correctly (lower case).
	Known func(word string) bool
	// MinCount is how often a word must appear mid-sentence with a capital
	// to count as a name (default 2).
	MinCount int
	// Limit caps the result (0 = no limit).
	Limit int
	// Lowercase is more of the book's text (System boxes, notes, other
	// chapters): a word written in lower case anywhere is an ordinary word,
	// not a name.
	Lowercase []string
}

var (
	tokenRe = regexp.MustCompile(`[\p{L}][\p{L}'’]*(?:-[\p{L}]+)*`)
	// honorificTail splits "Soren-nim" into the name and its honorific; the
	// honorific itself is in the starter glossary.
	honorificTail = regexp.MustCompile(`(?i)-(nim|ssi|san|sama|kun|chan|dono|senpai|sensei|hyung|hyungnim|noona|nuna|oppa|unnie|eonni|sunbae|seonbae|gege|jiejie|meimei|shixiong|shijie|shimei|shidi)$`)
)

// titles are capitalised English words that sit in front of names; voices
// say them fine.
var titles = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`mr mrs ms miss dr sir madam madame lord lady king queen prince princess emperor
		empress duke duchess count countess baron marquis earl knight saint god goddess gods professor teacher
		headmaster headmistress principal doctor captain general commander chief elder senior junior master
		young old big little brother sister mother father mom dad mama papa grandpa grandma grandmother
		grandfather uncle aunt auntie granny boss hero demon devil monster guild sect clan academy city
		system quest status level skill skills mana world heaven hell earth sky sun moon god's`) {
		m[w] = true
	}
	return m
}()

var gameSuffix = regexp.MustCompile(`(?i)-(rank|grade|class|tier|type|level|star|stage)$`)

type tally struct {
	mid, start, lower int
	example           string
}

// Detect finds likely names in sentences, using how the book itself writes
// each word: a name is almost always capitalised, even mid-sentence, while a
// normal word that is sometimes capitalised ("Status", "Level") also shows up
// in lower case somewhere in the book. No dictionary is needed.
func Detect(sentences []string, g *Glossary, o DetectOptions) []Candidate {
	if o.MinCount == 0 {
		o.MinCount = 2
	}
	words := map[string]*tally{}
	get := func(w string) *tally {
		t := words[w]
		if t == nil {
			t = &tally{}
			words[w] = t
		}
		return t
	}
	for _, s := range sentences {
		locs := tokenRe.FindAllStringIndex(s, -1)
		for i, l := range locs {
			w := strings.ReplaceAll(s[l[0]:l[1]], "’", "'")
			w = strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "'")
			if m := honorificTail.FindStringIndex(w); m != nil {
				w = w[:m[0]]
			}
			if w == "" {
				continue
			}
			first := []rune(w)[0]
			if !unicode.IsUpper(first) {
				get(strings.ToLower(w)).lower++
				continue
			}
			if isAllUpper(w) {
				continue // acronyms and shouting are the normalizer's job
			}
			t := get(strings.ToLower(w))
			if i == 0 || sentenceStart(s, l[0]) {
				t.start++
			} else {
				t.mid++
				if t.example == "" && len(s) < 240 {
					t.example = s
				}
			}
		}
	}
	for _, s := range o.Lowercase {
		for _, w := range tokenRe.FindAllString(s, -1) {
			if r := []rune(w)[0]; unicode.IsLower(r) {
				w = strings.TrimSuffix(strings.TrimSuffix(strings.ReplaceAll(w, "’", "'"), "'s"), "'")
				if t := words[strings.ToLower(w)]; t != nil {
					t.lower++
				}
			}
		}
	}
	// Remember the capitalised spelling of each word.
	spelling := map[string]string{}
	for _, s := range sentences {
		for _, w := range tokenRe.FindAllString(s, -1) {
			w = strings.TrimSuffix(strings.TrimSuffix(strings.ReplaceAll(w, "’", "'"), "'s"), "'")
			if m := honorificTail.FindStringIndex(w); m != nil {
				w = w[:m[0]]
			}
			if w != "" && unicode.IsUpper([]rune(w)[0]) {
				if _, ok := spelling[strings.ToLower(w)]; !ok {
					spelling[strings.ToLower(w)] = w
				}
			}
		}
	}
	var out []Candidate
	for lw, t := range words {
		if t.mid < o.MinCount || len([]rune(lw)) < 2 || titles[lw] || gameSuffix.MatchString(lw) ||
			strings.HasPrefix(lw, "i'") {
			continue
		}
		// A real word turns up in lower case too; allow a little noise.
		if t.lower*20 > t.mid+t.start {
			continue
		}
		term := spelling[lw]
		if term == "" {
			continue
		}
		if _, ok := g.Lookup(term); ok {
			continue
		}
		pin := IsPinyin(term)
		if !pin && o.Known != nil && o.Known(lw) {
			continue
		}
		c := Candidate{Term: term, Count: t.mid + t.start, Kind: "name", Example: t.example}
		if pin {
			c.Kind = "pinyin"
			c.Respell, _ = PinyinRespell(term)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Term < out[j].Term
	})
	if o.Limit > 0 && len(out) > o.Limit {
		out = out[:o.Limit]
	}
	return out
}

// sentenceStart reports whether the word at byte offset i opens a sentence
// or a quotation inside the segment.
func sentenceStart(s string, i int) bool {
	j := strings.TrimRightFunc(s[:i], func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`"'“‘([<【「*`, r) })
	if j == "" {
		return true
	}
	last := []rune(j)[len([]rune(j))-1]
	return strings.ContainsRune(".!?…:", last)
}

func isAllUpper(w string) bool {
	for _, r := range w {
		if unicode.IsLetter(r) && !unicode.IsUpper(r) {
			return false
		}
	}
	return true
}
