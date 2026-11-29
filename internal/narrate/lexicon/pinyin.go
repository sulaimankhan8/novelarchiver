package lexicon

import "strings"

// Pinyin support: translated Chinese novels are full of romanised names
// (Xiao Yan, Qin Feng, Zhao Lingxue) that English voices read letter by
// letter or guess wrong. PinyinRespell turns them into an English-looking
// respelling ("Shyow Yen") that Phonon and system voices read well enough
// for a first draft; a person still reviews it.

var pinyinInitials = []string{"zh", "ch", "sh", "b", "p", "m", "f", "d", "t", "n", "l", "g", "k", "h",
	"j", "q", "x", "r", "z", "c", "s", "y", "w"}

// pinyinFinals lists the finals each initial takes ("" = no initial).
var pinyinFinals = map[string][]string{
	"":   {"a", "o", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "er"},
	"b":  {"a", "o", "ai", "ei", "ao", "an", "en", "ang", "eng", "i", "ie", "iao", "ian", "in", "ing", "u"},
	"p":  {"a", "o", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "i", "ie", "iao", "ian", "in", "ing", "u"},
	"m":  {"a", "o", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "i", "ie", "iao", "iu", "ian", "in", "ing", "u"},
	"f":  {"a", "o", "ei", "ou", "an", "en", "ang", "eng", "u"},
	"d":  {"a", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "i", "ie", "iao", "iu", "ian", "ing", "u", "uo", "ui", "uan", "un"},
	"t":  {"a", "e", "ai", "ao", "ou", "an", "ang", "eng", "ong", "i", "ie", "iao", "ian", "ing", "u", "uo", "ui", "uan", "un"},
	"n":  {"a", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "i", "ie", "iao", "iu", "ian", "in", "iang", "ing", "u", "uo", "uan", "v", "ve"},
	"l":  {"a", "e", "ai", "ei", "ao", "ou", "an", "ang", "eng", "ong", "i", "ia", "ie", "iao", "iu", "ian", "in", "iang", "ing", "u", "uo", "uan", "un", "v", "ve"},
	"g":  {"a", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"k":  {"a", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"h":  {"a", "e", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"j":  {"i", "ia", "ie", "iao", "iu", "ian", "in", "iang", "ing", "iong", "u", "ue", "uan", "un"},
	"q":  {"i", "ia", "ie", "iao", "iu", "ian", "in", "iang", "ing", "iong", "u", "ue", "uan", "un"},
	"x":  {"i", "ia", "ie", "iao", "iu", "ian", "in", "iang", "ing", "iong", "u", "ue", "uan", "un"},
	"zh": {"a", "e", "i", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"ch": {"a", "e", "i", "ai", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"sh": {"a", "e", "i", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "u", "ua", "uo", "uai", "ui", "uan", "un", "uang"},
	"r":  {"e", "i", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "uo", "ui", "uan", "un"},
	"z":  {"a", "e", "i", "ai", "ei", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "uo", "ui", "uan", "un"},
	"c":  {"a", "e", "i", "ai", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "uo", "ui", "uan", "un"},
	"s":  {"a", "e", "i", "ai", "ao", "ou", "an", "en", "ang", "eng", "ong", "u", "uo", "ui", "uan", "un"},
	"y":  {"a", "e", "i", "ao", "ou", "an", "in", "ang", "ing", "ong", "u", "ue", "uan", "un"},
	"w":  {"a", "o", "u", "ai", "ei", "an", "en", "ang", "eng"},
}

var syllables = func() map[string][2]string {
	m := map[string][2]string{}
	for ini, fins := range pinyinFinals {
		for _, f := range fins {
			m[ini+f] = [2]string{ini, f}
		}
	}
	return m
}()

var initialSay = map[string]string{"b": "b", "p": "p", "m": "m", "f": "f", "d": "d", "t": "t", "n": "n", "l": "l",
	"g": "g", "k": "k", "h": "h", "j": "j", "q": "ch", "x": "sh", "zh": "j", "ch": "ch", "sh": "sh", "r": "r",
	"z": "dz", "c": "ts", "s": "s", "y": "y", "w": "w", "": ""}

var finalSay = map[string]string{"a": "ah", "o": "aw", "e": "uh", "i": "ee", "u": "oo", "v": "ew", "ai": "eye",
	"ei": "ay", "ao": "ow", "ou": "oh", "an": "ahn", "en": "un", "ang": "ahng", "eng": "ung", "ong": "oong",
	"er": "ar", "ia": "yah", "ie": "yeh", "iao": "yow", "iu": "yoh", "ian": "yen", "in": "een", "iang": "yahng",
	"ing": "ing", "iong": "yoong", "ua": "wah", "uo": "waw", "uai": "why", "ui": "way", "uan": "wahn",
	"un": "oon", "uang": "wahng", "ue": "yweh", "ve": "yweh"}

// special readings where the initial changes the final.
func saySyllable(ini, fin string) string {
	switch {
	case fin == "i" && (ini == "zh" || ini == "ch" || ini == "sh" || ini == "r"):
		return initialSay[ini] + "r"
	case fin == "i" && (ini == "z" || ini == "c" || ini == "s"):
		return initialSay[ini] + "uh"
	case ini == "y":
		switch fin {
		case "i":
			return "ee"
		case "an":
			return "yen"
		case "u":
			return "yoo"
		case "uan":
			return "ywen"
		case "un":
			return "yoon"
		case "ue":
			return "yweh"
		case "ou":
			return "yoh"
		case "ao":
			return "yow"
		case "in":
			return "yin"
		case "ing":
			return "ying"
		}
		return "y" + finalSay[fin]
	case ini == "w":
		switch fin {
		case "u":
			return "woo"
		case "ei":
			return "way"
		case "en":
			return "wun"
		case "eng":
			return "wung"
		}
		return "w" + finalSay[fin]
	case ini == "j" || ini == "q" || ini == "x":
		switch fin {
		case "u":
			return initialSay[ini] + "oo"
		case "uan":
			return initialSay[ini] + "wen"
		case "un":
			return initialSay[ini] + "oon"
		}
		return initialSay[ini] + finalSay[fin] // "xiao" -> "shyow"
	}
	return initialSay[ini] + finalSay[fin]
}

// splitPinyin splits a lower-case word into pinyin syllables, preferring
// fewer, longer syllables. It returns nil if the word isn't pinyin.
func splitPinyin(w string) [][2]string {
	w = strings.ReplaceAll(strings.ToLower(w), "ü", "v")
	w = strings.ReplaceAll(w, "'", "")
	n := len(w)
	best := make([][][2]string, n+1)
	ok := make([]bool, n+1)
	ok[0] = true
	for i := 0; i < n; i++ {
		if !ok[i] {
			continue
		}
		for l := 6; l >= 1; l-- {
			if i+l > n {
				continue
			}
			syl, found := syllables[w[i:i+l]]
			if !found {
				continue
			}
			cand := append(append([][2]string{}, best[i]...), syl)
			if !ok[i+l] || len(cand) < len(best[i+l]) {
				best[i+l], ok[i+l] = cand, true
			}
		}
	}
	if !ok[n] {
		return nil
	}
	return best[n]
}

// pinyinSignature finds spellings English words almost never have:
// x/q/zh starts, "ao", "iu", "ui", "uo", "iao", "iang", "ong" finals, etc.
func pinyinSignature(sy [][2]string) bool {
	for _, s := range sy {
		switch s[0] {
		case "x", "q", "zh", "c", "z":
			return true
		}
		switch s[1] {
		case "ao", "iu", "ui", "uo", "iao", "ian", "iang", "iong", "ong", "uan", "uang", "ue", "ve", "uai", "ei", "ou", "eng":
			return true
		}
	}
	return false
}

// IsPinyin reports whether w looks like a romanised Chinese word.
func IsPinyin(w string) bool {
	sy := splitPinyin(w)
	return sy != nil && pinyinSignature(sy)
}

// PinyinRespell returns an English respelling of a pinyin word, keeping a
// capital first letter: "Xiao" -> "Shyow", "Lingxue" -> "Ling-shyweh".
func PinyinRespell(w string) (string, bool) {
	sy := splitPinyin(w)
	if sy == nil || !pinyinSignature(sy) {
		return "", false
	}
	parts := make([]string, len(sy))
	for i, s := range sy {
		parts[i] = saySyllable(s[0], s[1])
	}
	out := strings.Join(parts, "-")
	if w != "" && w[0] >= 'A' && w[0] <= 'Z' {
		out = strings.ToUpper(out[:1]) + out[1:]
	}
	return out, true
}

// PinyinSyllables splits a romanised Chinese word into (initial, final)
// pairs, or returns nil if it doesn't look like pinyin.
func PinyinSyllables(w string) [][2]string {
	sy := splitPinyin(w)
	if sy == nil || !pinyinSignature(sy) {
		return nil
	}
	return sy
}
