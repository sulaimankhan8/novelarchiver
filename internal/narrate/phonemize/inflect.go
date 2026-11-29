package phonemize

import "strings"

// Kokoro's lexicon (misaki's dictionaries) leaves out many regular
// inflections, which misaki builds with rules at run time. sherpa-onnx
// doesn't, so we do: the suffix's sound depends on the base's last phoneme.

func lastPhone(p string) rune {
	r := []rune(strings.TrimRight(p, "ˈˌː"))
	if len(r) == 0 {
		return 0
	}
	return r[len(r)-1]
}

func sibilant(r rune) bool  { return strings.ContainsRune("szʃʒʧʤ", r) }
func voiceless(r rune) bool { return strings.ContainsRune("ptkfθsʃʧ", r) }

// suffixSound appends an inflection to base phonemes.
func suffixSound(p, suffix string) string {
	l := lastPhone(p)
	switch suffix {
	case "s": // plural, third person, possessive
		switch {
		case sibilant(l):
			return p + "ᵻz"
		case voiceless(l):
			return p + "s"
		}
		return p + "z"
	case "ed":
		switch {
		case l == 't' || l == 'd':
			return p + "ᵻd"
		case voiceless(l):
			return p + "t"
		}
		return p + "d"
	case "ing":
		return p + "ɪŋ"
	case "er":
		return p + "əɹ"
	case "est":
		return p + "ᵻst"
	case "ly":
		return p + "li"
	case "ness":
		return p + "nəs"
	case "ful":
		return p + "fəl"
	case "less":
		return p + "ləs"
	case "ment":
		return p + "mənt"
	case "ll":
		return p + "l"
	case "d":
		return p + "d"
	case "ve":
		return p + "v"
	case "re":
		return p + "ɹ"
	case "nt":
		return p + "ᵊnt"
	}
	return p
}

type suffixRule struct{ cut, add, suffix string }

var suffixRules = []suffixRule{
	{"'s", "", "s"}, {"s'", "", "s"}, {"'ll", "", "ll"}, {"'d", "", "d"}, {"'ve", "", "ve"}, {"'re", "", "re"},
	{"n't", "", "nt"},
	{"ies", "y", "s"}, {"es", "", "s"}, {"s", "", "s"},
	{"ied", "y", "ed"}, {"ed", "", "ed"}, {"ed", "e", "ed"}, {"d", "", "ed"},
	{"ying", "y", "ing"}, {"ing", "", "ing"}, {"ing", "e", "ing"},
	{"ier", "y", "er"}, {"er", "", "er"}, {"r", "", "er"}, {"iest", "y", "est"}, {"est", "", "est"}, {"st", "", "est"},
	{"ily", "y", "ly"}, {"ly", "", "ly"}, {"iness", "y", "ness"}, {"ness", "", "ness"},
	{"ful", "", "ful"}, {"less", "", "less"}, {"ment", "", "ment"},
}

// inflect phonemizes w from a lexicon base word plus suffix rules, nesting
// once ("monsters'" -> monster, "hesitated" -> hesitate).
func (l *Lexicon) inflect(w string) (string, bool) {
	return l.inflectDepth(w, 2)
}

func (l *Lexicon) inflectDepth(w string, depth int) (string, bool) {
	if depth == 0 {
		return "", false
	}
	for _, r := range suffixRules {
		if !strings.HasSuffix(w, r.cut) || len(w) <= len(r.cut)+1 {
			continue
		}
		base := w[:len(w)-len(r.cut)] + r.add
		if p, ok := l.baseFor(base, depth); ok {
			return suffixSound(p, r.suffix), true
		}
		// stopped -> stop, running -> run
		if r.add == "" && len(base) > 2 && base[len(base)-1] == base[len(base)-2] && !strings.HasSuffix(base, "ss") {
			if p, ok := l.baseFor(base[:len(base)-1], depth); ok {
				return suffixSound(p, r.suffix), true
			}
		}
	}
	return "", false
}

func (l *Lexicon) baseFor(base string, depth int) (string, bool) {
	if p, ok := l.Lookup(base); ok {
		return p, true
	}
	return l.inflectDepth(base, depth-1)
}
