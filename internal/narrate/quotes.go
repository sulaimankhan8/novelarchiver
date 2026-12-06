package narrate

import (
	"strings"
	"unicode"
)

// Quote marks are found once per paragraph, never per sentence: a speech
// of several sentences ("I'm going. Don't follow me.") is one quote, so
// the sentence split can't hand its second half to the narrator.
//
// Rules, in order:
//   - Curly “ ”, Japanese 「 」 『 』 and « » pair as written.
//   - Single ‘ ’ quote speech too (British style, many translations); a ’
//     between letters is an apostrophe ("don’t"), and ‘ before "em",
//     "cause" or a number is one too ("‘em", "‘90s").
//   - Straight " has no direction. When a paragraph has an even number of
//     them they pair in order; with an odd number (a typo), each one opens
//     or closes by what's around it: after a space it opens, before a space
//     or punctuation it closes. A " after a number is inches (5'11") and
//     never a quote.
//   - A quote left open runs to the end of its paragraph and no further
//     (the paragraph reports it, for a speech that carries on).
//   - A closing mark with nothing open, after speech punctuation, closes a
//     quote whose opening mark was left out: `Go away," she said.`

// quoteSpans marks the runes of a paragraph that are inside quotes (the
// marks included), and reports whether the paragraph ends inside one.
func quoteSpans(rs []rune) (mask []bool, open bool) {
	mask = make([]bool, len(rs))
	straight := straightRoles(rs)
	var closer rune // the mark that closes the quote we're in; 0 = none
	start := -1     // where the quote we're in began
	seen := false   // a quote has opened in this paragraph
	for i, r := range rs {
		if closer == 0 {
			switch {
			case r == '“' || r == '„':
				closer, start = '”', i
			case r == '「':
				closer, start = '」', i
			case r == '『':
				closer, start = '』', i
			case r == '«':
				closer, start = '»', i
			case r == '‘' && !apostropheOpen(rs, i):
				closer, start = '’', i
			case r == '"' && straight[i] == roleOpen:
				closer, start = '"', i
			case (r == '”' || r == '」' || r == '』' || r == '»' || r == '"' && straight[i] == roleClose) && !seen && afterSpeech(rs, i):
				// The opening mark was left out: quote from the paragraph's start.
				a := 0
				for a < i && unicode.IsSpace(rs[a]) {
					a++
				}
				for k := a; k <= i; k++ {
					mask[k] = true
				}
				seen = true
			}
			if closer != 0 {
				mask[i] = true
				seen = true
			}
			continue
		}
		mask[i] = true
		if closes(closer, rs, i, straight) {
			closer, start = 0, -1
		}
	}
	return mask, closer != 0 && start >= 0
}

// closes reports whether rs[i] ends the quote that closer would end.
func closes(closer rune, rs []rune, i int, straight []quoteRole) bool {
	r := rs[i]
	switch closer {
	case '”', '"':
		// Mixed marks are common ("“Go," she said): either double closes.
		// A " that opens means the last quote was never closed: it runs on.
		return r == '”' || r == '"' && straight[i] == roleClose
	case '’':
		return r == '’' && !letterAfter(rs, i) // not "don’t"
	}
	return r == closer
}

type quoteRole int

const (
	roleNone  quoteRole = iota // not a quote mark (inches)
	roleOpen                   // opens a quote
	roleClose                  // closes one
)

// straightRoles decides what each straight " in a paragraph does.
func straightRoles(rs []rune) []quoteRole {
	roles := make([]quoteRole, len(rs))
	var at []int
	for i, r := range rs {
		if r != '"' {
			continue
		}
		if i > 0 && (asciiDigit(rs[i-1]) || (rs[i-1] == '\'' || rs[i-1] == '′') && i > 1 && asciiDigit(rs[i-2])) {
			continue // 12", 5'11": inches
		}
		at = append(at, i)
	}
	// Pair them in order when they're even and not mixed with curly marks
	// (where a " may close a “).
	if len(at)%2 == 0 && !strings.ContainsAny(string(rs), "“”") {
		for k, i := range at {
			if k%2 == 0 {
				roles[i] = roleOpen
			} else {
				roles[i] = roleClose
			}
		}
		return roles
	}
	// An odd count: one is stray or missing its partner. Go by context.
	in := false
	for _, i := range at {
		opens, closes := opensHere(rs, i), closesHere(rs, i)
		switch {
		case !in && (opens || !closes):
			roles[i], in = roleOpen, true
		case in && (closes || !opens):
			roles[i], in = roleClose, false
		case !in && closes:
			roles[i] = roleClose // a closer with nothing open (see quoteSpans)
		default:
			// An opener while one is open: the last one was never closed.
			// Treat this mark as the start of a new quote.
			roles[i] = roleOpen
		}
	}
	return roles
}

// opensHere: the mark follows the start, a space or an opening bracket or
// dash, and comes before a word.
func opensHere(rs []rune, i int) bool {
	before := i == 0 || unicode.IsSpace(rs[i-1]) || strings.ContainsRune("([{—–-", rs[i-1])
	after := i+1 < len(rs) && !unicode.IsSpace(rs[i+1])
	return before && after
}

// closesHere: the mark follows a word or punctuation and comes before the
// end, a space or punctuation.
func closesHere(rs []rune, i int) bool {
	before := i > 0 && !unicode.IsSpace(rs[i-1])
	after := i+1 >= len(rs) || unicode.IsSpace(rs[i+1]) || unicode.IsPunct(rs[i+1])
	return before && after
}

// afterSpeech: the mark follows the punctuation that ends spoken words.
func afterSpeech(rs []rune, i int) bool {
	return i > 0 && strings.ContainsRune(",.!?…—–-~", rs[i-1])
}

func asciiDigit(r rune) bool { return r >= '0' && r <= '9' }

func letterAfter(rs []rune, i int) bool {
	return i+1 < len(rs) && unicode.IsLetter(rs[i+1])
}

// apostropheOpen: a ‘ that elides letters ("‘em", "‘cause", "‘90s"), or
// sits inside a word, rather than opening a quote.
func apostropheOpen(rs []rune, i int) bool {
	if i > 0 && unicode.IsLetter(rs[i-1]) {
		return true
	}
	if i+1 >= len(rs) || unicode.IsSpace(rs[i+1]) {
		return true
	}
	if unicode.IsDigit(rs[i+1]) {
		return true
	}
	j := i + 1
	for j < len(rs) && unicode.IsLetter(rs[j]) {
		j++
	}
	switch strings.ToLower(string(rs[i+1 : j])) {
	case "em", "cause", "til", "tis", "twas", "bout", "round", "n", "kay", "nuff", "sup", "fraid":
		return true
	}
	return false
}

// runsOf turns a mask over rs[a:b] into rune ranges relative to a.
func runsOf(mask []bool, a, b int) [][2]int {
	var out [][2]int
	for i := a; i < b; i++ {
		if !mask[i] {
			continue
		}
		if n := len(out); n > 0 && out[n-1][1] == i-a {
			out[n-1][1] = i - a + 1
		} else {
			out = append(out, [2]int{i - a, i - a + 1})
		}
	}
	return out
}

// quoteRuns returns a segment's quoted stretches of Text (rune ranges).
// Segments from Build carry them, found over the whole paragraph; for any
// other segment they're found in its own text.
func quoteRuns(seg Segment) [][2]int {
	if seg.quotesSet {
		return seg.Quotes
	}
	rs := []rune(seg.Text)
	m, _ := quoteSpans(rs)
	return runsOf(m, 0, len(rs))
}

func mostlyQuoted(rs []rune, mask []bool) bool {
	letters, in := 0, 0
	for i, r := range rs {
		if unicode.IsLetter(r) {
			letters++
			if mask[i] {
				in++
			}
		}
	}
	return letters > 0 && in*2 >= letters
}
