package phonemize

import (
	"strings"

	"novelarchiver/internal/narrate/lexicon"
)

// Pinyin to Kokoro phonemes, approximated with English-voice sounds
// (tones are not marked in translated novels anyway).

var pyInitial = map[string]string{"b": "b", "p": "p", "m": "m", "f": "f", "d": "d", "t": "t", "n": "n", "l": "l",
	"g": "ɡ", "k": "k", "h": "h", "j": "ʤ", "q": "ʧ", "x": "ʃ", "zh": "ʤ", "ch": "ʧ", "sh": "ʃ", "r": "ɹ",
	"z": "ʣ", "c": "ʦ", "s": "s", "y": "j", "w": "w", "": ""}

var pyFinal = map[string]string{"a": "ɑ", "o": "ɔ", "e": "ə", "i": "i", "u": "u", "v": "u", "ai": "I", "ei": "A",
	"ao": "W", "ou": "O", "an": "ɑn", "en": "ən", "ang": "ɑŋ", "eng": "əŋ", "ong": "ʊŋ", "er": "ɑɹ",
	"ia": "jɑ", "ie": "jɛ", "iao": "jW", "iu": "jO", "ian": "jɛn", "in": "in", "iang": "jɑŋ", "ing": "iŋ",
	"iong": "jʊŋ", "ua": "wɑ", "uo": "wɔ", "uai": "wI", "ui": "wA", "uan": "wɑn", "un": "wən", "uang": "wɑŋ",
	"ue": "wɛ", "ve": "wɛ"}

func pinyinSyllable(ini, fin string) string {
	switch {
	case fin == "i" && (ini == "zh" || ini == "ch" || ini == "sh" || ini == "r"):
		return pyInitial[ini] + "ɚ"
	case fin == "i" && (ini == "z" || ini == "c" || ini == "s"):
		return pyInitial[ini] + "ɨ"
	case ini == "y" && fin == "i":
		return "i"
	case ini == "y" && fin == "an":
		return "jɛn"
	case ini == "y" && (fin == "in" || fin == "ing"):
		return pyFinal[fin]
	case ini == "w" && fin == "u":
		return "wu"
	case (ini == "j" || ini == "q" || ini == "x" || ini == "y") && (fin == "un" || fin == "uan"):
		return pyInitial[ini] + map[string]string{"un": "yn", "uan": "ɥɛn"}[fin]
	}
	return pyInitial[ini] + pyFinal[fin]
}

// Pinyin pronounces a pinyin word, stressing the first syllable.
func Pinyin(w string) (string, bool) {
	sy := lexicon.PinyinSyllables(w)
	if sy == nil {
		return "", false
	}
	parts := make([]string, len(sy))
	for i, s := range sy {
		parts[i] = pinyinSyllable(s[0], s[1])
	}
	out := strings.Join(parts, "")
	// stress mark before the first vowel
	for i, r := range out {
		if strings.ContainsRune("ɑɔəiuIAWOɚɨɛ", r) {
			return out[:i] + "ˈ" + out[i:], true
		}
	}
	return out, true
}
