package phonemize

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Letter-to-sound rules for words no dictionary has: mostly invented names
// in fantasy and LitRPG novels (Soren, Latifa, Evangeline, Aetherion). The
// rules aim for what an English reader would say on first sight, which is
// also what a listener expects. They are a first draft; the pronunciation
// screen lets people correct any name.
//
// Output uses Kokoro's (misaki's) symbols: A=eɪ, I=aɪ, O=oʊ, W=aʊ, Y=ɔɪ,
// stress ˈ written just before the stressed vowel.

type unit struct {
	s     string // letters
	vowel bool
}

var consonantGraphemes = []string{"tch", "sch", "ch", "sh", "th", "ph", "gh", "ck", "ng", "qu", "wh", "dg", "kh", "zh"}
var vowelGraphemes = []string{"eau", "aa", "ae", "ai", "ay", "au", "aw", "ea", "ee", "ei", "ey", "eu", "ew", "ie", "oa", "oi", "oy", "oo", "ou", "ow", "ue", "ui"}

func isVowelLetter(b byte) bool { return strings.IndexByte("aeiou", b) >= 0 }

// letters lower-cases w and keeps a-z only (accents are stripped).
func letters(w string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(w)) {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func split(w string) []unit {
	var us []unit
	for i := 0; i < len(w); {
		matched := false
		// Word-final "ea" and "oe" are two vowels: Ethea, Astrea, Zoe.
		for _, g := range vowelGraphemes {
			if strings.HasPrefix(w[i:], g) && !(i+len(g) == len(w) && (g == "ea")) {
				us = append(us, unit{g, true})
				i += len(g)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		for _, g := range consonantGraphemes {
			// "ng" before a vowel is n + g: angel, Evangeline, ranger.
			if g == "ng" && i+2 < len(w) && (isVowelLetter(w[i+2]) || w[i+2] == 'y') {
				continue
			}
			if strings.HasPrefix(w[i:], g) {
				us = append(us, unit{g, false})
				i += len(g)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		c := w[i]
		switch {
		case isVowelLetter(c):
			us = append(us, unit{string(c), true})
		case c == 'y':
			// y is a vowel after a consonant or at the end (Ryan, Lily),
			// a consonant at the start or before a vowel (Yara, Maya).
			prevCons := i > 0 && !isVowelLetter(w[i-1])
			nextVowel := i+1 < len(w) && isVowelLetter(w[i+1])
			us = append(us, unit{"y", (prevCons || i == len(w)-1) && !(nextVowel && i == 0)})
		default:
			// double consonant: tt -> t
			if len(us) == 0 || us[len(us)-1].vowel || us[len(us)-1].s != string(c) {
				us = append(us, unit{string(c), false})
			}
		}
		i++
	}
	return us
}

var onsetClusters = map[string]bool{"bl": true, "br": true, "cl": true, "cr": true, "dr": true, "fl": true, "fr": true,
	"gl": true, "gr": true, "pl": true, "pr": true, "tr": true, "thr": true, "shr": true, "sc": true, "sk": true,
	"sl": true, "sm": true, "sn": true, "sp": true, "st": true, "sw": true, "tw": true, "str": true, "spr": true,
	"scr": true, "kr": true, "kl": true, "chr": true, "phr": true, "qu": true}

type syllable struct {
	onset, coda []unit
	nucleus     unit
	stressed    bool
}

func (s syllable) open() bool { return len(s.coda) == 0 }

// syllabify groups units around vowel nuclei. A lone consonant between
// vowels starts the next syllable (V.CV); two or more split after the first
// unless they form an onset cluster (V.CCV).
func syllabify(us []unit) []syllable {
	var nuclei []int
	for i, u := range us {
		if u.vowel {
			nuclei = append(nuclei, i)
		}
	}
	if len(nuclei) == 0 {
		return nil
	}
	syls := make([]syllable, len(nuclei))
	for k, ni := range nuclei {
		syls[k].nucleus = us[ni]
	}
	syls[0].onset = us[:nuclei[0]]
	last := nuclei[len(nuclei)-1]
	syls[len(syls)-1].coda = us[last+1:]
	for k := 0; k+1 < len(nuclei); k++ {
		mid := us[nuclei[k]+1 : nuclei[k+1]]
		cut := 0 // how many go to the coda of syllable k
		switch {
		case len(mid) <= 1:
			cut = 0
		default:
			cut = 1
			var cl strings.Builder
			for _, u := range mid[1:] {
				cl.WriteString(u.s)
			}
			if len(mid) == 2 && onsetClusters[mid[0].s+mid[1].s] {
				cut = 0
			} else if len(mid) > 2 && !onsetClusters[cl.String()] && len(mid[1:]) > 1 {
				cut = len(mid) - 1
			}
		}
		syls[k].coda = mid[:cut]
		syls[k+1].onset = mid[cut:]
	}
	return syls
}

var longDigraph = map[string]bool{"ee": true, "ea": true, "ai": true, "ay": true, "oo": true, "oa": true, "ei": true, "ey": true, "ie": true, "ue": true, "ui": true, "au": true, "aw": true, "ou": true, "ow": true, "oi": true, "oy": true, "eau": true, "aa": true}

// stress picks the stressed syllable of a name.
func stress(syls []syllable, w string) int {
	n := len(syls)
	switch {
	case n == 1:
		return 0
	case n == 2:
		if longDigraph[syls[1].nucleus.s] || strings.HasSuffix(w, "elle") || strings.HasSuffix(w, "ette") ||
			strings.HasSuffix(w, "aine") || strings.HasSuffix(w, "eene") || strings.HasSuffix(w, "ique") {
			return 1
		}
		return 0
	}
	// Three or more: names ending in a vowel stress the penultimate
	// (la-TEE-fa, e-le-a-NO-ra); others follow the Latin rule — a heavy
	// penultimate takes the stress, otherwise the one before it
	// (e-VAN-ge-line, AE-the-rion).
	lastLetter := w[len(w)-1]
	if isVowelLetter(lastLetter) || lastLetter == 'y' {
		return n - 2
	}
	pen := syls[n-2]
	if !pen.open() || longDigraph[pen.nucleus.s] {
		return n - 2
	}
	return n - 3
}

func vowelSound(s syllable, final, rhotic, twoSyl bool) string {
	v := s.nucleus.s
	if len(v) > 1 {
		d := map[string]string{"aa": "ɑ", "ae": "A", "ai": "A", "ay": "A", "au": "ɔ", "aw": "ɔ", "ea": "i", "ee": "i",
			"ei": "A", "ey": "A", "eu": "ju", "ew": "ju", "ie": "i", "oa": "O", "oi": "Y", "oy": "Y", "oo": "u",
			"ou": "W", "ow": "O", "ue": "u", "ui": "u", "eau": "O"}[v]
		if v == "ae" && rhotic {
			return "ɛ"
		}
		return d
	}
	if rhotic {
		switch {
		case !s.stressed:
			return "ə"
		case v == "a":
			return "ɑ"
		case v == "o":
			return "ɔ"
		}
		return "ɜ"
	}
	open := s.open()
	switch v {
	case "a":
		switch {
		case s.stressed:
			return "æ"
		case final:
			return "ə"
		}
		return "ə"
	case "e":
		switch {
		case s.stressed && (!open || twoSyl):
			return "ɛ"
		case s.stressed:
			return "i"
		case final && open:
			return "i"
		}
		return "ə"
	case "i":
		switch {
		case s.stressed && open:
			return "i"
		case s.stressed:
			return "ɪ"
		case final && open:
			return "i"
		}
		return "ɪ"
	case "o":
		switch {
		case s.stressed && open:
			return "O"
		case s.stressed:
			return "ɑ"
		case open:
			return "O"
		}
		return "ə"
	case "u":
		switch {
		case s.stressed && open:
			return "u"
		case s.stressed:
			return "ʌ"
		case final && open:
			return "u"
		}
		return "ə"
	case "y":
		switch {
		case s.stressed && open:
			return "I"
		case final:
			return "i"
		}
		return "ɪ"
	}
	return "ə"
}

// consonantSound maps a consonant unit given the letter after it.
func consonantSound(u unit, next string, first bool) string {
	soft := next != "" && strings.ContainsAny(next[:1], "eiy")
	switch u.s {
	case "c":
		if soft {
			return "s"
		}
		return "k"
	case "g":
		if soft {
			return "ʤ"
		}
		return "ɡ"
	case "ch":
		if strings.HasPrefix(next, "r") {
			return "k"
		}
		return "ʧ"
	case "tch":
		return "ʧ"
	case "sch":
		return "sk"
	case "sh":
		return "ʃ"
	case "zh":
		return "ʒ"
	case "th":
		return "θ"
	case "ph":
		return "f"
	case "gh":
		if first {
			return "ɡ"
		}
		return ""
	case "kh":
		return "k"
	case "ck", "k", "q":
		return "k"
	case "ng":
		return "ŋ"
	case "qu":
		return "kw"
	case "wh", "w":
		return "w"
	case "dg", "j":
		return "ʤ"
	case "r":
		return "ɹ"
	case "x":
		if first {
			return "z"
		}
		return "ks"
	case "y":
		return "j"
	case "h":
		return "h"
	}
	return u.s
}

// interjections the lexicon lacks and letter rules get wrong.
var interjections = map[string]string{"hehe": "hˌihˈi", "haha": "hˌɑhˈɑ", "hahaha": "hˌɑhɑhˈɑ", "hihi": "hˌihˈi",
	"urgh": "ˈɜɹɡ", "ugh": "ˈʌɡ", "argh": "ˈɑɹɡ", "aargh": "ˈɑɹɡ", "hmph": "hˈʌmf", "tsk": "ˈtɪsk", "pfft": "pˈɸt",
	"agh": "ˈɑɡ", "gah": "ɡˈɑ", "oof": "ˈuf", "ack": "ˈæk", "aah": "ˈɑ", "ooh": "ˈu", "eek": "ˈik", "whoa": "wˈO", "huh": "hˈʌ", "meh": "mˈɛ", "nah": "nˈæ", "yay": "jˈA"}

// Guess pronounces a word with English letter-to-sound rules.
func Guess(word string) string {
	w := letters(word)
	if w == "" {
		return ""
	}
	if p, ok := interjections[w]; ok {
		return p
	}
	// Silent letters at the start: knight, wright, gnome, psyche.
	for _, p := range []string{"kn", "wr", "gn", "ps"} {
		if strings.HasPrefix(w, p) && len(w) > 3 {
			w = w[1:]
			break
		}
	}
	us := split(w)
	// A final consonant+e is silent (Lotte, Evangeline), except in very
	// short words (Efe) where it's the only other vowel.
	silentE := false
	if n := len(us); n >= 3 && us[n-1].s == "e" && !us[n-2].vowel {
		vowels := 0
		for _, u := range us[:n-1] {
			if u.vowel {
				vowels++
			}
		}
		if vowels >= 1 {
			silentE = true
			us = us[:n-1]
		}
	}
	// An i or e before another vowel, after a consonant, glides into it:
	// Lavinia -> la-vi-nya, Darius -> da-ryus. Not at the start.
	for i := 1; i+1 < len(us); i++ {
		if us[i].vowel && us[i].s == "i" && us[i+1].vowel && !us[i-1].vowel {
			us[i] = unit{"y", false}
		}
	}
	syls := syllabify(us)
	if len(syls) == 0 {
		return spellOut(w)
	}
	sw := w
	if silentE {
		sw = w[:len(w)-1]
	}
	st := stress(syls, sw)
	syls[st].stressed = true
	var b strings.Builder
	flat := []unit{}
	for _, s := range syls {
		flat = append(flat, s.onset...)
		flat = append(flat, s.nucleus)
		flat = append(flat, s.coda...)
	}
	pos := 0
	nextLetters := func(i int) string {
		var r strings.Builder
		for _, u := range flat[i+1:] {
			r.WriteString(u.s)
		}
		if silentE && i == len(flat)-1 {
			return "e"
		}
		if silentE && r.Len() == 0 {
			return "e"
		}
		return r.String()
	}
	for k, s := range syls {
		for _, c := range s.onset {
			b.WriteString(consonantSound(c, nextLetters(pos), pos == 0))
			pos++
		}
		rhotic := len(s.coda) > 0 && s.coda[0].s == "r"
		if s.stressed {
			b.WriteString("ˈ")
		}
		// The two-syllable short-e rule (REN-ard, EF-a) needs a consonant
		// after the vowel; Theo keeps a long e.
		shortE := len(syls) == 2 && k == 0 && len(syls[1].onset) > 0
		b.WriteString(vowelSound(s, k == len(syls)-1, rhotic, shortE))
		pos++
		for _, c := range s.coda {
			b.WriteString(consonantSound(c, nextLetters(pos), false))
			pos++
		}
	}
	return b.String()
}

var letterNames = map[rune]string{'a': "A", 'b': "bi", 'c': "si", 'd': "di", 'e': "i", 'f': "ɛf", 'g': "ʤi", 'h': "Aʧ",
	'i': "I", 'j': "ʤA", 'k': "kA", 'l': "ɛl", 'm': "ɛm", 'n': "ɛn", 'o': "O", 'p': "pi", 'q': "kju", 'r': "ɑɹ",
	's': "ɛs", 't': "ti", 'u': "ju", 'v': "vi", 'w': "dʌbᵊlju", 'x': "ɛks", 'y': "wI", 'z': "zi"}

func spellOut(w string) string {
	var parts []string
	for _, r := range w {
		if p, ok := letterNames[unicode.ToLower(r)]; ok {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}

// ---- respellings -------------------------------------------------------------

// Respellings are written for people: "Shyow-yen", "Eh-THAY-uh", "dahn-tyen".
// A capitalised-whole syllable is stressed; otherwise the first one is.
var respellVowels = []struct{ s, p string }{
	{"eye", "I"}, {"igh", "I"}, {"ah", "ɑ"}, {"aw", "ɔ"}, {"ay", "A"}, {"ai", "A"}, {"ee", "i"}, {"eh", "ɛ"},
	{"ih", "ɪ"}, {"oh", "O"}, {"er", "ɚ"}, {"oo", "u"}, {"ow", "W"}, {"oy", "Y"}, {"uh", "ʌ"}, {"ew", "ju"}, {"ie", "I"},
	{"ye", "I"}, {"a", "æ"}, {"e", "ɛ"}, {"i", "ɪ"}, {"o", "ɑ"}, {"u", "ʌ"},
}

var respellCons = []struct{ s, p string }{
	{"tch", "ʧ"}, {"ch", "ʧ"}, {"sh", "ʃ"}, {"zh", "ʒ"}, {"th", "θ"}, {"ng", "ŋ"}, {"ph", "f"}, {"ts", "ʦ"},
	{"dz", "ʣ"}, {"j", "ʤ"}, {"g", "ɡ"}, {"c", "k"}, {"q", "k"}, {"x", "ks"}, {"y", "j"}, {"r", "ɹ"},
}

// Respelled pronounces a respelling. Words are separated by spaces and
// syllables by hyphens.
func Respelled(resp string) string {
	var words []string
	for _, w := range strings.Fields(resp) {
		words = append(words, respellWord(w))
	}
	return strings.Join(words, " ")
}

func respellWord(word string) string {
	parts := strings.FieldsFunc(word, func(r rune) bool { return r == '-' })
	stressAt := 0
	for i, p := range parts {
		if len(p) > 1 && strings.ToUpper(p) == p && strings.ToLower(p) != p {
			stressAt = i
			break
		}
	}
	var b strings.Builder
	for i, part := range parts {
		s := strings.ToLower(part)
		if !strings.ContainsAny(s, "aeiouy") && strings.HasSuffix(s, "r") {
			s = s[:len(s)-1] + "er" // "shr" -> "sher": syllabic r
		}
		vowelDone := false
		for j := 0; j < len(s); {
			matched := false
			for _, v := range respellVowels {
				// "ye" is a vowel only at the end ("bye"); before a vowel y glides.
				if strings.HasPrefix(s[j:], v.s) && !(v.s == "ye" && j+2 < len(s)) {
					if !vowelDone && i == stressAt {
						b.WriteString("ˈ")
					}
					p := v.p
					if v.s == "uh" && i != stressAt {
						p = "ə"
					}
					b.WriteString(p)
					vowelDone = true
					j += len(v.s)
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			for _, c := range respellCons {
				if strings.HasPrefix(s[j:], c.s) {
					b.WriteString(c.p)
					j += len(c.s)
					matched = true
					break
				}
			}
			if !matched {
				if s[j] >= 'a' && s[j] <= 'z' {
					b.WriteByte(s[j])
				}
				j++
			}
		}
	}
	return b.String()
}
