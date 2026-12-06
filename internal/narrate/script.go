// Package narrate turns a saved chapter into a narration script: an ordered
// list of spoken segments (sentences, System lines, notes, the title), each
// with who says it, the words to say, the pause that follows, and where it
// sits in the chapter's HTML so the reader can highlight it.
//
// The script is the single source of truth for listen mode. Both platforms
// build it with the same Go code, so a chapter sounds the same everywhere;
// the voice engines only ever see the finished spoken text.
package narrate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
)

// Version changes whenever segmenting or normalization changes what a
// script contains, so cached scripts (and the audio made from them) are
// rebuilt.
const Version = 1

// Kind is what a segment is.
type Kind string

const (
	KindTitle    Kind = "title"
	KindProse    Kind = "prose"
	KindDialogue Kind = "dialogue"
	KindSystem   Kind = "system" // in-story System screens and status sheets
	KindNote     Kind = "note"   // author / translator notes, Patreon plugs
)

// Speakers used before casting exists.
const (
	SpeakerNarrator = "narrator"
	SpeakerSystem   = "system"
	SpeakerNote     = "note"
)

// Pause is the boundary after a segment. The audio layer turns it into
// silence; the order below is from shortest to longest.
type Pause string

const (
	PauseNone      Pause = ""
	PauseClause    Pause = "clause"    // a forced split inside a sentence
	PauseSentence  Pause = "sentence"  // next sentence, same paragraph
	PauseSpeaker   Pause = "speaker"   // dialogue <-> narration in a paragraph
	PauseLine      Pause = "line"      // next line of the same System box
	PauseParagraph Pause = "paragraph" // next paragraph
	PauseSystem    Pause = "system"    // into or out of a System box
	PauseBeat      Pause = "beat"      // a silent `"..."` paragraph
	PauseTitle     Pause = "title"     // after the chapter title
	PauseScene     Pause = "scene"     // a scene break (***, <hr>)
	PauseEnd       Pause = "end"       // end of chapter
)

var pauseRank = map[Pause]int{PauseNone: 0, PauseClause: 1, PauseSentence: 2, PauseSpeaker: 3, PauseLine: 4,
	PauseParagraph: 5, PauseSystem: 6, PauseBeat: 7, PauseTitle: 8, PauseScene: 9, PauseEnd: 10}

// Longer returns whichever pause is longer.
func Longer(a, b Pause) Pause {
	if pauseRank[b] > pauseRank[a] {
		return b
	}
	return a
}

// Segment is one spoken unit, usually a sentence.
type Segment struct {
	ID      int    `json:"id"`
	Kind    Kind   `json:"kind"`
	Speaker string `json:"speaker"`
	// Block is the index of the chapter fragment's top-level element (its
	// element children, in order). Start and End are UTF-16 offsets into
	// that element's textContent, which is what the browser's Range API
	// counts in.
	Block int `json:"block"`
	Start int `json:"start"`
	End   int `json:"end"`
	// Text is the source text of the segment; Spoken is what the voice says.
	Text   string `json:"text"`
	Spoken string `json:"spoken"`
	Pause  Pause  `json:"pause"`
	// Box groups consecutive System lines (1-based; 0 = not in a box).
	Box int `json:"box,omitempty"`
	// Quotes are the quoted stretches of Text (rune ranges), found over the
	// whole paragraph, so a quote of several sentences stays one quote.
	Quotes [][2]int `json:"quotes,omitempty"`
	// QuoteOpen marks the last segment of a paragraph that ends inside a
	// quote never closed: a speech that carries on in the next paragraph.
	QuoteOpen bool `json:"quoteOpen,omitempty"`
	quotesSet bool // Quotes were found by Build (else: from Text alone)
}

// Box is a run of System lines: a pop-up, a quest notice or a status sheet.
type Box struct {
	ID       int  `json:"id"`
	First    int  `json:"first"` // first segment ID
	Last     int  `json:"last"`  // last segment ID
	Lines    int  `json:"lines"`
	IsStatus bool `json:"isStatus,omitempty"` // a "Label: value" sheet
}

// Script is a narrated chapter.
type Script struct {
	Version    int       `json:"version"`
	Chapter    int       `json:"chapter"`
	Title      string    `json:"title"`
	SourceHash string    `json:"sourceHash"`
	Segments   []Segment `json:"segments"`
	Boxes      []Box     `json:"boxes,omitempty"`
}

// HashSource identifies a chapter fragment's content.
func HashSource(fragment string) string {
	h := sha256.Sum256([]byte(fragment))
	return "sha256:" + hex.EncodeToString(h[:16])
}

// Save writes the script as JSON.
func (s *Script) Save(path string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads a saved script. It returns an error for a script written by an
// older Version, so the caller rebuilds it.
func Load(path string) (*Script, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Script
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Version != Version {
		return nil, errStale
	}
	return &s, nil
}

type staleErr struct{}

func (staleErr) Error() string { return "narration script is from an older version" }

var errStale error = staleErr{}
