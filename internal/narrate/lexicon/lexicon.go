// Package lexicon is the pronunciation glossary for listen mode.
//
// Every voice engine gets names wrong in its own way, and they take fixes in
// different forms: Kokoro wants phonemes, Phonon and system voices only take
// text. So each entry keeps both an English respelling ("Shyow Yen") and,
// optionally, phonemes. Lookups go user -> novel -> shipped starter list; the
// first layer that knows a word wins.
package lexicon

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Entry is one glossary term.
type Entry struct {
	Term    string   `json:"term"`
	Aliases []string `json:"aliases,omitempty"`
	// Respell is how to write the term so an English voice says it right.
	Respell string `json:"respell,omitempty"`
	// Phonemes is the Kokoro phoneme string, when someone has written one.
	Phonemes string `json:"phonemes,omitempty"`
	Note     string `json:"note,omitempty"`
	// Reviewed is false for entries the detector proposed and nobody has
	// listened to yet.
	Reviewed bool `json:"reviewed,omitempty"`
}

// File is a saved glossary (pronunciation.json in a novel's folder).
type File struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

//go:embed starter.json
var starterJSON []byte

var (
	starterOnce sync.Once
	starter     []Entry
)

// Starter is the shipped glossary of cultivation, wuxia and honorific terms.
func Starter() []Entry {
	starterOnce.Do(func() {
		var f File
		if err := json.Unmarshal(starterJSON, &f); err == nil {
			starter = f.Entries
		}
	})
	return starter
}

// Load reads a glossary file. A missing file is an empty glossary.
func Load(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return f.Entries, nil
}

// Save writes a glossary file, sorted by term.
func Save(path string, entries []Entry) error {
	sorted := append([]Entry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool { return strings.ToLower(sorted[i].Term) < strings.ToLower(sorted[j].Term) })
	data, err := json.MarshalIndent(File{Version: 1, Entries: sorted}, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Glossary looks terms up across layers.
type Glossary struct {
	byKey map[string]*Entry
	re    *regexp.Regexp // every term and alias, longest first
	// suffix matches honorifics written after a hyphen: "Tanaka-san".
	// Terms starting with "-" are suffixes, so "San Francisco" is safe.
	suffix *regexp.Regexp
}

// New builds a glossary from layers, highest priority first
// (user, novel, Starter()).
func New(layers ...[]Entry) *Glossary {
	g := &Glossary{byKey: map[string]*Entry{}}
	var forms, suffixes []string
	for _, layer := range layers {
		for i := range layer {
			e := &layer[i]
			for _, f := range append([]string{e.Term}, e.Aliases...) {
				k := strings.ToLower(strings.TrimSpace(f))
				if k == "" {
					continue
				}
				if _, taken := g.byKey[k]; !taken {
					g.byKey[k] = e
					if strings.HasPrefix(k, "-") {
						suffixes = append(suffixes, regexp.QuoteMeta(strings.TrimSpace(f)))
					} else {
						forms = append(forms, regexp.QuoteMeta(strings.TrimSpace(f)))
					}
				}
			}
		}
	}
	if len(forms) > 0 {
		sort.Slice(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
		// Whole words only; a hyphen counts as a word edge so "Lin-ge" style
		// honorifics ("Soren-nim") still match their suffix entry.
		g.re = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}'])(` + strings.Join(forms, "|") + `)($|[^\p{L}\p{N}'])`)
	}
	if len(suffixes) > 0 {
		sort.Slice(suffixes, func(i, j int) bool { return len(suffixes[i]) > len(suffixes[j]) })
		g.suffix = regexp.MustCompile(`(?i)(\p{L})(` + strings.Join(suffixes, "|") + `)($|[^\p{L}\p{N}])`)
	}
	return g
}

// Lookup finds a term or alias (case-insensitive).
func (g *Glossary) Lookup(term string) (Entry, bool) {
	if g == nil {
		return Entry{}, false
	}
	e, ok := g.byKey[strings.ToLower(strings.TrimSpace(term))]
	if !ok {
		return Entry{}, false
	}
	return *e, true
}

// Len is the number of distinct terms and aliases.
func (g *Glossary) Len() int {
	if g == nil {
		return 0
	}
	return len(g.byKey)
}

// Respell rewrites every known term in text with its respelling, for voices
// that only take text. Terms with no respelling are left alone.
func (g *Glossary) Respell(text string) string {
	if g == nil {
		return text
	}
	if g.suffix != nil {
		text = g.suffix.ReplaceAllStringFunc(text, func(m string) string {
			sm := g.suffix.FindStringSubmatch(m)
			if e := g.byKey[strings.ToLower(sm[2])]; e != nil && e.Respell != "" {
				return sm[1] + e.Respell + sm[3]
			}
			return m
		})
	}
	if g.re == nil {
		return text
	}
	// The separator groups are part of each match, so adjacent terms
	// ("Xiao Yan") need a second pass.
	for pass := 0; pass < 2; pass++ {
		text = g.re.ReplaceAllStringFunc(text, func(m string) string {
			sm := g.re.FindStringSubmatch(m)
			e := g.byKey[strings.ToLower(sm[2])]
			if e == nil || e.Respell == "" {
				return m
			}
			return sm[1] + matchCase(sm[2], e.Respell) + sm[3]
		})
	}
	return text
}

// matchCase capitalises the respelling when the source word was.
func matchCase(src, respell string) string {
	if src == "" || respell == "" {
		return respell
	}
	if src[0] >= 'A' && src[0] <= 'Z' && respell[0] >= 'a' && respell[0] <= 'z' {
		return strings.ToUpper(respell[:1]) + respell[1:]
	}
	return respell
}
