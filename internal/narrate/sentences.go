package narrate

import (
	"strings"
	"unicode"
)

// abbreviations end with a full stop that does not end a sentence.
var abbreviations = map[string]bool{
	"mr": true, "mrs": true, "ms": true, "dr": true, "st": true, "jr": true, "sr": true, "prof": true,
	"lv": true, "lvl": true, "vs": true, "etc": true, "e.g": true, "i.e": true, "no": true, "vol": true,
	"ch": true, "ep": true, "mt": true, "ft": true, "approx": true, "capt": true, "gen": true, "lt": true,
	"col": true, "sgt": true, "rev": true, "fig": true, "inc": true, "ltd": true, "co": true, "sec": true,
	"min": true, "max": true, "hr": true, "hrs": true, "km": true, "kg": true, "cm": true, "mm": true,
}

const terminals = ".!?…。！？"
const closers = "\"'”’)]】」』>*»"

// splitSentences returns [start, end) rune ranges of the sentences in rs,
// trimmed of surrounding space.
func splitSentences(rs []rune) [][2]int {
	var out [][2]int
	add := func(a, b int) {
		for a < b && unicode.IsSpace(rs[a]) {
			a++
		}
		for b > a && unicode.IsSpace(rs[b-1]) {
			b--
		}
		if a < b {
			out = append(out, [2]int{a, b})
		}
	}
	start := 0
	for i := 0; i < len(rs); i++ {
		if !strings.ContainsRune(terminals, rs[i]) {
			continue
		}
		j := i + 1
		for j < len(rs) && strings.ContainsRune(terminals, rs[j]) {
			j++
		}
		singleDot := rs[i] == '.' && j == i+1
		for j < len(rs) && strings.ContainsRune(closers, rs[j]) {
			j++
		}
		if j >= len(rs) {
			break
		}
		if !unicode.IsSpace(rs[j]) {
			i = j - 1
			continue // "3.5", "e.g.x", "Wait...what"
		}
		k := j
		for k < len(rs) && unicode.IsSpace(rs[k]) {
			k++
		}
		if k >= len(rs) {
			break
		}
		next := rs[k]
		if unicode.IsLower(next) {
			i = k - 1
			continue // `"Hey!" he said`, "Wait... then"
		}
		if singleDot && isAbbreviation(rs, i) {
			i = k - 1
			continue
		}
		add(start, j)
		start = k
		i = k - 1
	}
	add(start, len(rs))
	return out
}

// isAbbreviation reports whether the word ending at the full stop rs[dot]
// is an abbreviation or an initial ("J. K.").
func isAbbreviation(rs []rune, dot int) bool {
	a := dot
	for a > 0 && (unicode.IsLetter(rs[a-1]) || rs[a-1] == '.') {
		a--
	}
	w := strings.ToLower(string(rs[a:dot]))
	if w == "" {
		return false
	}
	if abbreviations[w] {
		return true
	}
	word := []rune(string(rs[a:dot]))
	return len(word) == 1 && unicode.IsUpper(word[0])
}

// clauseCut returns a rune index inside rs where a long sentence can be cut
// at clause punctuation (after , ; : or a dash), nearest to want, or -1.
// The cut never leaves a piece shorter than minPiece runes.
func clauseCut(rs []rune, want, minPiece int) int {
	best := -1
	for i := minPiece; i < len(rs)-minPiece; i++ {
		if !strings.ContainsRune(",;:—–", rs[i]) {
			continue
		}
		cut := i + 1
		if best < 0 || abs(cut-want) < abs(best-want) {
			best = cut
		}
	}
	return best
}

// wordCut returns the space nearest to want, or -1.
func wordCut(rs []rune, want int) int {
	best := -1
	for i := 1; i < len(rs)-1; i++ {
		if unicode.IsSpace(rs[i]) && (best < 0 || abs(i-want) < abs(best-want)) {
			best = i + 1
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
