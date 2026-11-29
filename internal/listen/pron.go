package listen

import (
	"errors"
	"fmt"
	"html"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"novelarchiver/internal/narrate"
	"novelarchiver/internal/narrate/lexicon"
)

// Pronunciation (Phase 4): each novel has a pronunciation.json in its
// folder, layered over the shipped glossary. An entry respells a name so
// the voice says it right ("Xiao" -> "Shyow"). Editing it re-renders only
// chapters that contain the term (the render key covers the respelled
// text; see Renderer.key).

const pronFile = "pronunciation.json"

type glossCache struct {
	mod  time.Time
	size int64
	g    *lexicon.Glossary
}

// glossaryFor is the novel's glossary: its own entries over the shipped
// ones.
func (r *Renderer) glossaryFor(slug string) *lexicon.Glossary {
	p, err := r.Store.FilePath(slug, pronFile)
	if err != nil {
		return r.Glossary
	}
	st, err := os.Stat(p)
	if err != nil {
		return r.Glossary // no entries of its own
	}
	r.glossMu.Lock()
	defer r.glossMu.Unlock()
	if c, ok := r.gloss[slug]; ok && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		return c.g
	}
	entries, err := lexicon.Load(p)
	if err != nil {
		return r.Glossary
	}
	g := lexicon.New(entries, lexicon.Starter())
	if r.gloss == nil {
		r.gloss = map[string]glossCache{}
	}
	r.gloss[slug] = glossCache{mod: st.ModTime(), size: st.Size(), g: g}
	return g
}

// Pronunciations is a novel's pronunciation screen: its own entries, and
// names the detector thinks need a look (not yet in the list).
type Pronunciations struct {
	Entries []lexicon.Entry     `json:"entries"`
	Review  []lexicon.Candidate `json:"review"`
}

func (s *Service) pronPath(slug string) (string, error) {
	return s.Store.FilePath(slug, pronFile)
}

func (s *Service) loadPron(slug string) ([]lexicon.Entry, error) {
	p, err := s.pronPath(slug)
	if err != nil {
		return nil, err
	}
	return lexicon.Load(p)
}

// GetPronunciations lists a novel's entries and up to 40 names to review,
// found in the chapters saved so far (the most frequent first).
func (s *Service) GetPronunciations(slug string) (Pronunciations, error) {
	entries, err := s.loadPron(slug)
	if err != nil {
		return Pronunciations{}, err
	}
	out := Pronunciations{Entries: entries}
	if out.Entries == nil {
		out.Entries = []lexicon.Entry{}
	}
	b, err := s.Store.Load(slug)
	if err != nil {
		return out, err
	}
	// The suggestions take a few seconds on a phone: keep them until the
	// novel's chapters or the list change.
	var ids []int
	for _, c := range b.Chapters {
		if Listenable(b, c) {
			ids = append(ids, c.Number)
		}
	}
	cacheKey := fmt.Sprint(slug, "|", len(ids), "|", len(entries))
	s.mu.Lock()
	if c, ok := s.pronReview[slug]; ok && c.key == cacheKey {
		out.Review = c.review
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()
	r := &Renderer{Store: s.Store}
	// Names come from the story's sentences (the first 80 chapters); the
	// text of up to 300 chapters shows which capitalised words are ordinary
	// words ("strength" in lower case somewhere means Strength isn't a
	// name). That needs only the plain text, which is far cheaper than a
	// narration script.
	var sentences, other []string
	for i, n := range ids {
		if i >= 300 {
			break
		}
		if i < 80 {
			sc, err := r.Script(b, n)
			if err != nil {
				continue
			}
			for _, seg := range sc.Segments {
				if seg.Kind == narrate.KindProse || seg.Kind == narrate.KindDialogue {
					sentences = append(sentences, seg.Text)
				} else {
					other = append(other, seg.Text)
				}
			}
			continue
		}
		var body string
		if b.Foreign() {
			body, err = s.Store.ReadTranslation(slug, n)
		} else {
			body, err = s.Store.ReadChapter(slug, n)
		}
		if err == nil {
			other = append(other, html.UnescapeString(tagRe.ReplaceAllString(body, " ")))
		}
	}
	g := lexicon.New(entries, lexicon.Starter())
	out.Review = lexicon.Detect(sentences, g, lexicon.DetectOptions{Limit: 40, MinCount: 3, Lowercase: other})
	if out.Review == nil {
		out.Review = []lexicon.Candidate{}
	}
	s.mu.Lock()
	if s.pronReview == nil {
		s.pronReview = map[string]reviewCache{}
	}
	s.pronReview[slug] = reviewCache{key: cacheKey, review: out.Review}
	s.mu.Unlock()
	return out, nil
}

type reviewCache struct {
	key    string
	review []lexicon.Candidate
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// SavePronunciation adds or changes how a term is said. An empty respelling
// with no phonemes removes the entry.
func (s *Service) SavePronunciation(slug, term, respell string) (Pronunciations, error) {
	term = strings.TrimSpace(term)
	respell = strings.TrimSpace(respell)
	if term == "" || len([]rune(term)) > 60 || len([]rune(respell)) > 120 {
		return Pronunciations{}, errors.New("a term (up to 60 characters) and its respelling (up to 120) are needed")
	}
	entries, err := s.loadPron(slug)
	if err != nil {
		return Pronunciations{}, err
	}
	var out []lexicon.Entry
	found := false
	for _, e := range entries {
		if strings.EqualFold(e.Term, term) {
			found = true
			if respell == "" && e.Phonemes == "" {
				continue // removed
			}
			e.Respell, e.Reviewed = respell, true
		}
		out = append(out, e)
	}
	if !found && respell != "" {
		out = append(out, lexicon.Entry{Term: term, Respell: respell, Reviewed: true})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Term) < strings.ToLower(out[j].Term) })
	p, err := s.pronPath(slug)
	if err != nil {
		return Pronunciations{}, err
	}
	if err := lexicon.Save(p, out); err != nil {
		return Pronunciations{}, err
	}
	// Chapters with the term are no longer fresh; the rest stay as they are.
	s.mu.Lock()
	for j := range s.fresh {
		if j.slug == slug {
			delete(s.fresh, j)
		}
	}
	s.mu.Unlock()
	s.kick()
	if out == nil {
		out = []lexicon.Entry{}
	}
	return Pronunciations{Entries: out, Review: []lexicon.Candidate{}}, nil
}

// SetPolicy changes what of a chapter is read aloud (boxes, notes, chime).
// Chapters it changes render again when played.
func (s *Service) SetPolicy(p Policy) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Config.Policy == p {
		return
	}
	s.Config.Policy = p
	if s.r != nil {
		c := s.r.config()
		c.Policy = p
		s.r.SetConfig(c)
	}
	s.fresh = map[job]bool{}
}
