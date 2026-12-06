// Package phonemize turns normalized sentences into Kokoro phonemes in Go.
//
// sherpa-onnx 2.x phonemizes Kokoro text through its lexicon only and
// silently skips every word it doesn't have: in the local library that was
// about 1 spoken word in 20, including "wanted", "monsters" and most names
// (see docs/research/listen-spikes.md). So InkShelfs never sends Kokoro text. It
// builds the phonemes itself and passes them as PhonemeCodepoints, and every
// word gets a pronunciation from, in order:
//
//  1. the glossary (per-user, per-novel, shipped), when an entry has phonemes
//  2. Kokoro's own lexicon
//  3. inflection rules on a lexicon word (monster -> monsters, want -> wanted)
//  4. the glossary respelling ("Shyow-yen"), read with respelling rules
//  5. pinyin rules for romanised Chinese
//  6. English letter-to-sound rules (names: Soren, Latifa, Evangeline)
//
// Nothing is ever dropped. Words from steps 4-6 are reported as guessed, so
// the pronunciation screen can offer them for review.
package phonemize

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Lexicon is a Kokoro (misaki-style) lexicon: word -> phonemes.
type Lexicon struct {
	words map[string]string
	// tokens is the set of phoneme characters the model accepts
	// (tokens.txt). Characters outside it are dropped from the output.
	tokens map[rune]bool
}

// DefaultKokoroDir is where the Kokoro voice pack is unpacked.
func DefaultKokoroDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if d, err := os.UserCacheDir(); err == nil {
			base = d
		}
	}
	return filepath.Join(base, "InkShelfs", "voices", "kokoro-multi-lang-v1_0")
}

// LoadKokoro reads lexicon-us-en.txt and tokens.txt from a voice pack
// folder.
func LoadKokoro(dir string) (*Lexicon, error) {
	l := &Lexicon{words: map[string]string{}}
	if err := l.addFile(filepath.Join(dir, "lexicon-us-en.txt")); err != nil {
		return nil, err
	}
	if toks, err := loadTokens(filepath.Join(dir, "tokens.txt")); err == nil {
		l.tokens = toks
	}
	return l, nil
}

// NewLexicon builds a lexicon from "word phonemes" pairs (for tests).
func NewLexicon(entries map[string]string) *Lexicon {
	l := &Lexicon{words: map[string]string{}}
	for w, p := range entries {
		l.words[strings.ToLower(w)] = strings.ReplaceAll(p, " ", "")
	}
	return l
}

func (l *Lexicon) addFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		w := strings.ToLower(fields[0])
		if _, dup := l.words[w]; !dup {
			l.words[w] = strings.Join(fields[1:], "")
		}
	}
	return sc.Err()
}

func loadTokens(path string) (map[rune]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	toks := map[rune]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		// "<char> <id>"; the space token is the line " 16".
		i := strings.LastIndexByte(line, ' ')
		if i < 0 {
			continue
		}
		sym := []rune(line[:i])
		if len(sym) == 1 {
			toks[sym[0]] = true
		}
	}
	return toks, nil
}

// Len is the number of words.
func (l *Lexicon) Len() int { return len(l.words) }

// Lookup returns the lexicon phonemes of a lower-case word.
func (l *Lexicon) Lookup(w string) (string, bool) {
	if l == nil {
		return "", false
	}
	p, ok := l.words[w]
	return p, ok
}

// Known reports whether a lower-case word is in the lexicon, directly or as
// an inflection of a lexicon word. It fits normalize.Options.Known.
func (l *Lexicon) Known(w string) bool {
	if _, ok := l.Lookup(w); ok {
		return true
	}
	_, ok := l.inflect(w)
	return ok
}

// Accepts reports whether the model has a token for r (true when no
// tokens.txt was loaded).
func (l *Lexicon) Accepts(r rune) bool {
	if l == nil || l.tokens == nil {
		return true
	}
	return l.tokens[r]
}
