package phonemize

import (
	"regexp"
	"strings"
	"unicode"

	"novelarchiver/internal/narrate/lexicon"
)

// Source says where a word's pronunciation came from.
type Source string

const (
	FromGlossary   Source = "glossary"   // an entry with phonemes
	FromLexicon    Source = "lexicon"    // Kokoro's dictionary
	FromInflection Source = "inflection" // dictionary word + suffix rule
	FromRespelling Source = "respelling" // glossary respelling read by rules
	FromPinyin     Source = "pinyin"     // romanised Chinese rules
	FromRules      Source = "rules"      // English letter-to-sound guess
)

// Guessed reports pronunciations nobody wrote down; they are worth a
// listen on the pronunciation screen.
func (s Source) Guessed() bool { return s == FromPinyin || s == FromRules }

// Word is one word of a phonemized sentence.
type Word struct {
	Text     string `json:"text"`
	Phonemes string `json:"phonemes"`
	Source   Source `json:"source"`
}

// Result is a phonemized sentence.
type Result struct {
	Phonemes string `json:"phonemes"`
	Words    []Word `json:"words"`
}

// Guessed lists the words whose pronunciation was guessed.
func (r Result) Guessed() []Word {
	var out []Word
	for _, w := range r.Words {
		if w.Source.Guessed() {
			out = append(out, w)
		}
	}
	return out
}

// Codepoints is the form sherpa-onnx's GenerationConfig.PhonemeCodepoints
// takes for one sentence.
func (r Result) Codepoints() []int32 {
	out := make([]int32, 0, len(r.Phonemes))
	for _, c := range r.Phonemes {
		out = append(out, int32(c))
	}
	return out
}

// Phonemizer turns normalized text into Kokoro phonemes.
type Phonemizer struct {
	Lex      *Lexicon
	Glossary *lexicon.Glossary
}

var tokenRe = regexp.MustCompile(`[\p{L}]+(?:['’][\p{L}]+)*['’]?|\.\.\.|[,.!?;:—…"“”()-]`)

const punct = `,.!?;:—…"()`

// Sentence phonemizes one normalized sentence (normalize.Text output).
func (p *Phonemizer) Sentence(text string) Result {
	toks := tokenRe.FindAllString(text, -1)
	var res Result
	var b strings.Builder
	words := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t == "...":
			t = "…"
			fallthrough
		case strings.ContainsAny(t, punct+"“”") && len([]rune(t)) == 1:
			switch t {
			case "“", "”":
				t = `"`
			}
			b.WriteString(t)
			continue
		case t == "-":
			continue
		}
		// Multi-word glossary terms first: "Xiao Yan", "Foundation Establishment".
		if n, w, ok := p.phrase(toks, i); ok {
			p.space(&b, words)
			b.WriteString(w.Phonemes)
			res.Words = append(res.Words, w)
			words++
			i += n - 1
			continue
		}
		hyphenSuffix := i > 0 && toks[i-1] == "-"
		w := p.Word(t, hyphenSuffix)
		w.Phonemes = p.contextual(t, w.Phonemes, toks, i)
		if hyphenSuffix && words > 0 {
			// "Tanaka-san": glue the honorific to the name.
		} else {
			p.space(&b, words)
		}
		b.WriteString(w.Phonemes)
		res.Words = append(res.Words, w)
		words++
	}
	res.Phonemes = p.filter(b.String())
	return res
}

func (p *Phonemizer) space(b *strings.Builder, words int) {
	if b.Len() == 0 {
		return
	}
	s := b.String()
	if words > 0 && !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, `"`) && !strings.HasSuffix(s, "(") {
		b.WriteByte(' ')
	} else if strings.HasSuffix(s, `"`) && strings.Count(s, `"`)%2 == 0 {
		b.WriteByte(' ') // after a closing quote
	}
}

// contextual fixes the two function words whose sound depends on context:
// "a" (ə, but A when spelled as a letter) and "the" (ðə, ði before a vowel).
func (p *Phonemizer) contextual(tok, ph string, toks []string, i int) string {
	isLetter := func(s string) bool { return len(s) == 1 && unicode.IsUpper(rune(s[0])) }
	switch strings.ToLower(tok) {
	case "a":
		prevLetter := i > 0 && isLetter(toks[i-1])
		nextLetter := i+1 < len(toks) && isLetter(toks[i+1])
		if tok == "A" && (prevLetter || nextLetter) {
			return "ˈA"
		}
		return "ə"
	case "the":
		if i+1 < len(toks) {
			next := p.Word(toks[i+1], false).Phonemes
			for _, r := range strings.TrimLeft(next, "ˈˌ") {
				if strings.ContainsRune("aeiouæɑɐɒɔəɛɜɪʊʌAIOWYᵊᵻ", r) {
					return "ði"
				}
				break
			}
		}
		return "ðə"
	}
	return ph
}

func (p *Phonemizer) phrase(toks []string, i int) (int, Word, bool) {
	if p.Glossary == nil {
		return 0, Word{}, false
	}
	for n := 3; n >= 2; n-- {
		if i+n > len(toks) {
			continue
		}
		parts := toks[i : i+n]
		ok := true
		for _, t := range parts {
			if !unicode.IsLetter([]rune(t)[0]) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		phrase := strings.Join(parts, " ")
		if e, found := p.Glossary.Lookup(phrase); found {
			if w, ok := entryWord(phrase, e); ok {
				return n, w, true
			}
		}
	}
	return 0, Word{}, false
}

func entryWord(text string, e lexicon.Entry) (Word, bool) {
	switch {
	case e.Phonemes != "":
		return Word{text, strings.ReplaceAll(e.Phonemes, " ", ""), FromGlossary}, true
	case e.Respell != "":
		return Word{text, Respelled(strings.TrimPrefix(e.Respell, "-")), FromRespelling}, true
	}
	return Word{}, false
}

// Word pronounces one word. hyphenSuffix is set for the part after a hyphen
// ("san" in "Tanaka-san"), so suffix glossary entries apply.
func (p *Phonemizer) Word(tok string, hyphenSuffix bool) Word {
	lw := strings.ToLower(strings.ReplaceAll(tok, "’", "'"))
	if p.Glossary != nil {
		if hyphenSuffix {
			if e, ok := p.Glossary.Lookup("-" + lw); ok {
				if w, ok := entryWord(tok, e); ok {
					return w
				}
			}
		}
		if e, ok := p.Glossary.Lookup(lw); ok {
			if w, ok := entryWord(tok, e); ok {
				return w
			}
		}
	}
	if ph, ok := p.Lex.Lookup(lw); ok {
		return Word{tok, ph, FromLexicon}
	}
	if ph, ok := p.Lex.inflect(lw); ok {
		return Word{tok, ph, FromInflection}
	}
	// A possessive or contraction of a word we must guess: "Soren's".
	for _, suf := range []struct{ cut, sound string }{{"'s", "s"}, {"s'", "s"}, {"'ll", "ll"}, {"'d", "d"}} {
		if strings.HasSuffix(lw, suf.cut) && len(lw) > len(suf.cut)+1 {
			base := p.Word(tok[:len(tok)-len(suf.cut)], false)
			base.Text, base.Phonemes = tok, suffixSound(base.Phonemes, suf.sound)
			return base
		}
	}
	if ph, ok := Pinyin(lw); ok && unicode.IsUpper([]rune(tok)[0]) {
		return Word{tok, ph, FromPinyin}
	}
	ph := Guess(lw)
	if ph == "" {
		ph = spellOut(letters(lw))
	}
	if ph == "" {
		// No Latin letters at all: a Greek letter used as a symbol (Σ, Ω), or
		// another script. Say Greek letters by name; others get a pause.
		var names []string
		for _, r := range lw {
			if n, ok := greekNames[r]; ok {
				names = append(names, n)
			}
		}
		ph = strings.Join(names, " ")
	}
	return Word{tok, ph, FromRules}
}

var greekNames = map[rune]string{'α': "ˈælfə", 'β': "bˈAtə", 'γ': "ɡˈæmə", 'δ': "dˈɛltə", 'ε': "ˈɛpsɪlɑn",
	'ζ': "zˈAtə", 'η': "ˈAtə", 'θ': "θˈAtə", 'ι': "IˈOtə", 'κ': "kˈæpə", 'λ': "lˈæmdə", 'μ': "mjˈu", 'ν': "nˈu",
	'ξ': "zˈI", 'ο': "ˈɑmɪkɹɑn", 'π': "pˈI", 'ρ': "ɹˈO", 'σ': "sˈɪɡmə", 'ς': "sˈɪɡmə", 'τ': "tˈW", 'υ': "ˈʌpsɪlɑn",
	'φ': "fˈI", 'χ': "kˈI", 'ψ': "sˈI", 'ω': "Oˈmɛɡə"}

// filter keeps only characters the model has tokens for.
func (p *Phonemizer) filter(s string) string {
	if p.Lex == nil || p.Lex.tokens == nil {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if p.Lex.Accepts(r) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
