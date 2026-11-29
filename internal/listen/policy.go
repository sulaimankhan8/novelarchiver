package listen

import (
	"math"
	"regexp"
	"strings"
	"sync"

	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
)

// Content policy (Phase 4): what of a chapter is read aloud. System boxes
// can be read in full, by their first line, by what changed (status
// sheets), or skipped with a chime; author and translator notes can be
// read, skipped, moved to the end, or skipped when they repeat earlier
// chapters' notes. The text on the page never changes: skipped lines just
// aren't highlighted while they're passed.

// Policy settings (Settings > Listening).
const (
	BoxesAuto    = "auto"    // short boxes read; long ones: first line and a chime; sheets: changes
	BoxesFull    = "full"    // every line
	BoxesFirst   = "first"   // the first line of each box
	BoxesChanges = "changes" // status sheets: only what changed; other boxes as auto
	BoxesSkip    = "skip"    // a chime instead of the box

	NotesAuto = "auto" // read, unless it repeats notes from earlier chapters
	NotesRead = "read"
	NotesEnd  = "end" // read at the end of the chapter
	NotesSkip = "skip"

	ChimeOff    = "off"
	ChimeSubtle = "subtle"
	ChimeGame   = "game"
)

// Policy is the content policy in Config.
type Policy struct {
	Boxes    string `json:"boxes,omitempty"`
	BoxLines int    `json:"boxLines,omitempty"` // auto: boxes up to this many lines are read (default 4)
	Notes    string `json:"notes,omitempty"`
	Chime    string `json:"chime,omitempty"`
}

func (p Policy) withDefaults() Policy {
	if p.Boxes == "" {
		p.Boxes = BoxesAuto
	}
	if p.BoxLines <= 0 {
		p.BoxLines = 4
	}
	if p.Notes == "" {
		p.Notes = NotesAuto
	}
	if p.Chime == "" {
		p.Chime = ChimeSubtle
	}
	return p
}

// SpeakerChime marks a unit that is a chime, not speech.
const SpeakerChime = "chime"

// planned is a chapter after the policy: the segments to speak, in order,
// and where chimes go (before the segment with that ID; -1 = at the end).
type planned struct {
	script *narrate.Script // Segments filtered and reordered
	chimes map[int]bool
}

// sheet is a status sheet's values by label (lower case), and its name.
type sheet struct {
	name   string
	values map[string]string
}

// sheetText drops the brackets some sites put around each line ("[Age: 21]").
func sheetText(t string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(t), "[]【】"))
}

var sheetLine = regexp.MustCompile(`^\s*([\p{L}][\p{L}\p{N}' ()/+&.\-]{0,38}?)\s*(?::|\s[-–—]\s)\s*(.+?)\s*$`)

// parseSheet reads a status box: "Label: value" lines, and the name line
// (a line without a label, usually the first: "Alex Stratos").
func parseSheet(segs []narrate.Segment) sheet {
	sh := sheet{values: map[string]string{}}
	for _, s := range segs {
		t := sheetText(s.Text)
		if m := sheetLine.FindStringSubmatch(t); m != nil {
			label := strings.ToLower(strings.TrimSpace(m[1]))
			if label == "name" && sh.name == "" {
				sh.name = strings.ToLower(m[2])
			}
			sh.values[label] = m[2]
		} else if sh.name == "" {
			sh.name = strings.ToLower(t)
		}
	}
	return sh
}

// boxSegs returns each box's segments.
func boxSegs(s *narrate.Script) map[int][]narrate.Segment {
	out := map[int][]narrate.Segment{}
	for _, seg := range s.Segments {
		if seg.Box > 0 {
			out[seg.Box] = append(out[seg.Box], seg)
		}
	}
	return out
}

// earlier finds what the policy needs from earlier chapters: the last
// status sheet per name before ch, and the notes of the few chapters
// before it. Scripts are built from the saved text (and cached).
type earlier struct {
	sheets map[string]sheet // name -> last sheet
	notes  []string
}

type earlierCache struct {
	mu sync.Mutex
	m  map[string]*narrate.Script // "slug/ch" -> script
}

func (c *earlierCache) script(r *Renderer, b *library.Book, ch int) *narrate.Script {
	key := b.Slug + "/" + itoa(ch)
	c.mu.Lock()
	if c.m == nil || len(c.m) > 200 {
		c.m = map[string]*narrate.Script{}
	}
	s, ok := c.m[key]
	c.mu.Unlock()
	if ok {
		return s
	}
	s, err := r.Script(b, ch)
	if err != nil {
		s = nil
	}
	c.mu.Lock()
	c.m[key] = s
	c.mu.Unlock()
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// lookBack is how many earlier chapters are searched for a status sheet.
const lookBack = 40

func (r *Renderer) earlierFor(b *library.Book, ch int, needSheets, needNotes bool) earlier {
	e := earlier{sheets: map[string]sheet{}}
	idx := -1
	for i, c := range b.Chapters {
		if c.Number == ch {
			idx = i
		}
	}
	if idx < 0 {
		return e
	}
	// Oldest first, so later sheets overwrite earlier ones.
	from := idx - lookBack
	if from < 0 {
		from = 0
	}
	for i := from; i < idx; i++ {
		c := b.Chapters[i]
		if !Listenable(b, c) {
			continue
		}
		wantNotes := needNotes && i >= idx-3
		if !needSheets && !wantNotes {
			continue
		}
		s := r.earlier.script(r, b, c.Number)
		if s == nil {
			continue
		}
		if needSheets {
			for id, segs := range boxSegs(s) {
				if boxIsStatus(s, id) {
					sh := parseSheet(segs)
					e.sheets[sh.name] = sh
				}
			}
		}
		if wantNotes {
			e.notes = append(e.notes, noteTexts(s)...)
		}
	}
	return e
}

func boxIsStatus(s *narrate.Script, id int) bool {
	for _, b := range s.Boxes {
		if b.ID == id {
			return b.IsStatus
		}
	}
	return false
}

// noteTexts are the chapter's notes, one string per run of note segments.
func noteTexts(s *narrate.Script) []string {
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, seg := range s.Segments {
		if seg.Kind == narrate.KindNote {
			cur = append(cur, seg.Text)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// shingles are a text's 3-word sequences, for comparing notes.
func shingles(t string) map[string]bool {
	w := strings.Fields(strings.ToLower(nonWord.ReplaceAllString(t, " ")))
	out := map[string]bool{}
	for i := 0; i+3 <= len(w); i++ {
		out[w[i]+" "+w[i+1]+" "+w[i+2]] = true
	}
	if len(w) > 0 && len(w) < 3 {
		out[strings.Join(w, " ")] = true
	}
	return out
}

var nonWord = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

// boilerplate is how alike a note must be to an earlier chapter's note to
// count as a repeat (a Patreon plug, a schedule).
const boilerplate = 0.5

// plan applies the policy to a chapter.
func (r *Renderer) plan(b *library.Book, s *narrate.Script, p Policy) planned {
	p = p.withDefaults()
	out := planned{chimes: map[int]bool{}}
	needSheets := p.Boxes == BoxesAuto || p.Boxes == BoxesChanges
	needNotes := p.Notes == NotesAuto
	hasSheet, hasNote := false, false
	for _, bx := range s.Boxes {
		if bx.IsStatus {
			hasSheet = true
		}
	}
	for _, seg := range s.Segments {
		if seg.Kind == narrate.KindNote {
			hasNote = true
			break
		}
	}
	var prev earlier
	if (needSheets && hasSheet) || (needNotes && hasNote) {
		prev = r.earlierFor(b, s.Chapter, needSheets && hasSheet, needNotes && hasNote)
	}

	// Which segments of each box to keep, and whether a chime marks it.
	boxes := boxSegs(s)
	keep := map[int]bool{}
	chimeBox := map[int]bool{}
	for _, bx := range s.Boxes {
		segs := boxes[bx.ID]
		if len(segs) == 0 {
			continue
		}
		mode := p.Boxes
		if mode == BoxesChanges && !bx.IsStatus {
			mode = BoxesAuto
		}
		if mode == BoxesAuto && bx.IsStatus {
			mode = BoxesChanges
		}
		switch mode {
		case BoxesFull:
			for _, sg := range segs {
				keep[sg.ID] = true
			}
		case BoxesFirst:
			keep[segs[0].ID] = true
		case BoxesSkip:
			chimeBox[bx.ID] = true
		case BoxesChanges:
			sh := parseSheet(segs)
			last, seen := prev.sheets[sh.name]
			if !seen {
				// First sheet for this name: its first lines, then a chime.
				for i, sg := range segs {
					if i < p.BoxLines {
						keep[sg.ID] = true
					}
				}
				chimeBox[bx.ID] = len(segs) > p.BoxLines
			} else {
				changed := 0
				for i, sg := range segs {
					m := sheetLine.FindStringSubmatch(sheetText(sg.Text))
					if m == nil {
						if i == 0 { // the name line, said if anything changed
							continue
						}
						keep[sg.ID] = true // a line that isn't "Label: value" (new skill text)
						changed++
						continue
					}
					label := strings.ToLower(strings.TrimSpace(m[1]))
					if old, ok := last.values[label]; !ok || old != m[2] {
						keep[sg.ID] = true
						changed++
					}
				}
				if changed > 0 && sheetLine.FindStringSubmatch(sheetText(segs[0].Text)) == nil {
					keep[segs[0].ID] = true
				}
				chimeBox[bx.ID] = changed == 0
			}
			prev.sheets[sh.name] = sh // a second sheet in this chapter compares with this one
		default: // auto, not a status sheet
			if len(segs) <= p.BoxLines {
				for _, sg := range segs {
					keep[sg.ID] = true
				}
			} else {
				keep[segs[0].ID] = true
				chimeBox[bx.ID] = true
			}
		}
	}

	// Notes: runs of note segments.
	var earlierShingles []map[string]bool
	for _, n := range prev.notes {
		earlierShingles = append(earlierShingles, shingles(n))
	}
	noteKeep := map[int]bool{}
	var atEnd []narrate.Segment
	{
		var run []narrate.Segment
		decide := func() {
			if len(run) == 0 {
				return
			}
			var texts []string
			for _, sg := range run {
				texts = append(texts, sg.Text)
			}
			keepRun := true
			switch p.Notes {
			case NotesSkip:
				keepRun = false
			case NotesAuto:
				sh := shingles(strings.Join(texts, " "))
				for _, e := range earlierShingles {
					if jaccard(sh, e) >= boilerplate {
						keepRun = false
						break
					}
				}
			}
			if keepRun {
				for _, sg := range run {
					if p.Notes == NotesEnd {
						atEnd = append(atEnd, sg)
					} else {
						noteKeep[sg.ID] = true
					}
				}
			}
			run = nil
		}
		for _, sg := range s.Segments {
			if sg.Kind == narrate.KindNote {
				run = append(run, sg)
			} else {
				decide()
			}
		}
		decide()
	}

	// The filtered script.
	ns := *s
	ns.Segments = nil
	pendingChime := false
	lastBox := 0
	for _, sg := range s.Segments {
		if lastBox != 0 && sg.Box != lastBox && chimeBox[lastBox] {
			pendingChime = true
		}
		lastBox = sg.Box
		var ok bool
		switch {
		case sg.Box > 0:
			ok = keep[sg.ID]
		case sg.Kind == narrate.KindNote:
			ok = noteKeep[sg.ID]
		default:
			ok = true
		}
		if !ok {
			continue
		}
		if pendingChime && p.Chime != ChimeOff {
			out.chimes[sg.ID] = true
		}
		pendingChime = false
		ns.Segments = append(ns.Segments, sg)
	}
	if lastBox != 0 && chimeBox[lastBox] {
		pendingChime = true
	}
	if len(atEnd) > 0 {
		if pendingChime && p.Chime != ChimeOff {
			out.chimes[atEnd[0].ID] = true
			pendingChime = false
		}
		ns.Segments = append(ns.Segments, atEnd...)
	}
	if pendingChime && p.Chime != ChimeOff {
		out.chimes[-1] = true
	}
	// Who reads what (cast.go). Last, so the split pieces keep their pauses.
	defer r.castPlan(b, s, &out)
	// The pause after the new last segment ends the chapter.
	if n := len(ns.Segments); n > 0 {
		ns.Segments[n-1].Pause = narrate.Longer(ns.Segments[n-1].Pause, narrate.PauseEnd)
	}
	out.script = &ns
	return out
}

// withChimes inserts chime units where the plan says.
func withChimes(units []narrate.Unit, chimes map[int]bool, style string) []narrate.Unit {
	if len(chimes) == 0 {
		return units
	}
	chime := narrate.Unit{Speaker: SpeakerChime, Text: style, Pause: narrate.PauseSystem}
	out := make([]narrate.Unit, 0, len(units)+len(chimes))
	for _, u := range units {
		if len(u.Segs) > 0 && chimes[u.Segs[0]] && (u.Part <= 1) {
			out = append(out, chime)
		}
		out = append(out, u)
	}
	if chimes[-1] {
		out = append(out, chime)
	}
	return out
}

// Chime makes a short sound in a style: "subtle" is a soft two-note bell,
// "game" a bright three-note rise. Both under 300 ms.
func Chime(style string, rate int) []float32 {
	notes := []float64{880, 1318.5}
	step, level := 0.09, 0.18
	if style == ChimeGame {
		notes = []float64{784, 1046.5, 1568}
		step, level = 0.07, 0.22
	}
	total := step*float64(len(notes)) + 0.08 // under 300 ms with the tail
	pcm := make([]float32, int(total*float64(rate)))
	for k, f := range notes {
		start := int(step * float64(k) * float64(rate))
		for i := start; i < len(pcm); i++ {
			t := float64(i-start) / float64(rate)
			env := math.Exp(-t*18) * math.Min(1, t*400) // fast attack, bell decay
			pcm[i] += float32(level * env * (math.Sin(2*math.Pi*f*t) + 0.3*math.Sin(2*math.Pi*2*f*t)))
		}
	}
	return pcm
}
