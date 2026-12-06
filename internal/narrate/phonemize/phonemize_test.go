package phonemize

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/narrate/lexicon"
	"novelarchiver/internal/narrate/normalize"
)

// A slice of Kokoro's lexicon, enough for the tests.
var testLex = NewLexicon(map[string]string{
	"the": "ð i", "a": "A", "monster": "m ˈɑ n s t ə ɹ", "want": "w ˈɑ n t", "minute": "m ˈɪ n ə t",
	"student": "s t ˈu d ᵊ n t", "believe": "b ə l ˈi v", "him": "h ˌɪ m", "box": "b ˈɑ k s", "stop": "s t ˈɑ p",
	"body": "b ˈɑ d i", "run": "ɹ ˈʌ n", "make": "m ˈA k", "he": "h i", "looked": "l ˈʊ k t", "at": "æ t",
	"and": "æ n d", "smiled": "s m ˈI l d", "goblin": "ɡ ˈɑ b l ə n", "e": "ˈi", "l": "ˈɛ l", "o": "ˈO",
	"apple": "ˈæ p ə l", "couldn't": "k ˌʊ d ᵊ n t", "hesitate": "h ˈɛ z ɪ t A t", "tiny": "t ˈI n i", "play": "p l ˈA",
})

func TestInflections(t *testing.T) {
	cases := map[string]string{
		"monsters": "mˈɑnstəɹz", "wanted": "wˈɑntᵻd", "wants": "wˈɑnts", "minutes": "mˈɪnəts",
		"students": "stˈudᵊnts", "believed": "bəlˈivd", "believes": "bəlˈivz", "boxes": "bˈɑksᵻz",
		"stopped": "stˈɑpt", "bodies": "bˈɑdiz", "running": "ɹˈʌnɪŋ", "making": "mˈAkɪŋ",
		"hesitated": "hˈɛzɪtAtᵻd", "goblins": "ɡˈɑblənz", "goblin's": "ɡˈɑblənz", "tiniest": "tˈIniᵻst",
	}
	for w, want := range cases {
		got, ok := testLex.inflect(w)
		if !ok || got != want {
			t.Errorf("inflect(%q) = %q, %v; want %q", w, got, ok, want)
		}
	}
	if _, ok := testLex.inflect("soren"); ok {
		t.Error("a name has no lexicon base")
	}
}

func TestGuess(t *testing.T) {
	cases := map[string]string{
		"Soren": "sˈOɹən", "Latifa": "lətˈifə", "Lavinia": "ləvˈɪnjə", "Evangeline": "əvˈænʤəlɪn",
		"Ryan": "ɹˈIən", "Clara": "klˈæɹə", "Elaine": "əlˈAn", "Zoe": "zˈOi", "Frieden": "fɹˈidən",
		"Lotte": "lˈɑt", "Theo": "θˈiO", "Renard": "ɹˈɛnəɹd", "Xenia": "zˈɛnjə", "Hehe": "hˌihˈi",
	}
	for w, want := range cases {
		if got := Guess(w); got != want {
			t.Errorf("Guess(%q) = %q, want %q", w, got, want)
		}
	}
	resp := map[string]string{"Shyow-yen": "ʃjˈWjɛn", "Eh-THAY-uh": "ɛθˈAə", "dahn-tyen": "dˈɑntjɛn", "chee": "ʧˈi"}
	for r, want := range resp {
		if got := Respelled(r); got != want {
			t.Errorf("Respelled(%q) = %q, want %q", r, got, want)
		}
	}
	if got, _ := Pinyin("Xiao"); got != "ʃjˈW" {
		t.Errorf("Pinyin(Xiao) = %q", got)
	}
}

func TestSentence(t *testing.T) {
	p := &Phonemizer{Lex: testLex, Glossary: lexicon.New([]lexicon.Entry{{Term: "Xiao Yan", Respell: "Shyow Yen"},
		{Term: "Ethea", Phonemes: "ˈɛθiə"}}, lexicon.Starter())}
	cases := map[string]string{
		"The monsters wanted minutes.":   "ðə mˈɑnstəɹz wˈɑntᵻd mˈɪnəts.",
		"The apple, and him.":            "ði ˈæpəl, ænd hˌɪm.",
		"He looked at Ethea and smiled.": "hi lˈʊkt æt ˈɛθiə ænd smˈIld.",
		"Soren's goblin couldn't.":       "sˈOɹənz ɡˈɑblən kˌʊdᵊnt.",
		"Xiao Yan smiled.":               "ʃjˈW jˈɛn smˈIld.",
		"He played E L O.":               "hi plˈAd ˈi ˈɛl ˈO.",
		`"A goblin!" he looked.`:         `"ə ɡˈɑblən!" hi lˈʊkt.`,
		"Wait... Tanaka-san smiled.":     "wˈAt… tənˈækəsˈɑn smˈIld.",
		"Σ goblin.":                      "sˈɪɡmə ɡˈɑblən.",
	}
	for in, want := range cases {
		r := p.Sentence(in)
		if r.Phonemes != want {
			t.Errorf("Sentence(%q)\n got  %q\n want %q", in, r.Phonemes, want)
		}
	}
	r := p.Sentence("Soren looked at Latifa.")
	var guessed []string
	for _, w := range r.Guessed() {
		guessed = append(guessed, w.Text)
	}
	if strings.Join(guessed, ",") != "Soren,Latifa" {
		t.Errorf("Guessed = %v", guessed)
	}
}

// TestLibraryCoverage phonemizes a whole library with the real Kokoro
// lexicon (set NARRATE_LIBRARY and have the voice pack installed). Every
// word must get phonemes made only of characters the model knows.
func TestLibraryCoverage(t *testing.T) {
	root := os.Getenv("NARRATE_LIBRARY")
	if root == "" {
		t.Skip("set NARRATE_LIBRARY to run")
	}
	lex, err := LoadKokoro(DefaultKokoroDir())
	if err != nil {
		t.Skip("Kokoro voice pack not installed:", err)
	}
	st, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	books, _ := st.List()
	for _, b := range books {
		var novel []lexicon.Entry
		if path, err := st.FilePath(b.Slug, "pronunciation.json"); err == nil {
			novel, _ = lexicon.Load(path)
		}
		p := &Phonemizer{Lex: lex, Glossary: lexicon.New(novel, lexicon.Starter())}
		sources := map[Source]int{}
		guessed := map[string]int{}
		words := 0
		for _, c := range b.Chapters {
			body, err := st.ReadChapter(b.Slug, c.Number)
			if err != nil {
				continue
			}
			s, _ := narrate.Build(body, narrate.Options{Chapter: c.Number, Title: c.Title, Normalize: normalize.Options{Known: lex.Known}})
			for _, g := range s.Segments {
				r := p.Sentence(g.Spoken)
				for _, w := range r.Words {
					words++
					sources[w.Source]++
					if w.Phonemes == "" {
						t.Errorf("ch %d: no phonemes for %q in %q", c.Number, w.Text, g.Spoken)
					}
					if w.Source.Guessed() {
						guessed[strings.ToLower(w.Text)]++
					}
				}
				for _, r := range r.Phonemes {
					if !lex.Accepts(r) {
						t.Fatalf("ch %d: phoneme %q not in tokens.txt (%q)", c.Number, r, g.Spoken)
					}
				}
			}
		}
		type kv struct {
			w string
			n int
		}
		var top []kv
		for w, n := range guessed {
			top = append(top, kv{w, n})
		}
		sort.Slice(top, func(i, j int) bool { return top[i].n > top[j].n })
		var sb strings.Builder
		for i, e := range top {
			if i == 25 {
				break
			}
			sb.WriteString(" " + e.w)
		}
		pct := func(s Source) float64 { return 100 * float64(sources[s]) / float64(words) }
		t.Logf("%s: %d words, dropped 0; lexicon %.2f%%, inflection %.2f%%, glossary %.2f%%, respelling %.2f%%, pinyin %.2f%%, rules %.2f%% (%d distinct guessed)\n   most guessed:%s",
			filepath.Base(b.Slug), words, pct(FromLexicon), pct(FromInflection), pct(FromGlossary), pct(FromRespelling), pct(FromPinyin), pct(FromRules), len(guessed), sb.String())
	}
}
