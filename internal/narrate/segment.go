package narrate

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"novelarchiver/internal/narrate/normalize"
)

// Options for Build.
type Options struct {
	Chapter int
	// Title is the chapter title from book.json. It is announced even when
	// the fragment has no heading of its own.
	Title     string
	Normalize normalize.Options
}

// line is one visual line of the chapter: a paragraph, a list item, a table
// row, or a piece of a paragraph split by <br>.
type line struct {
	block   int
	tag     string // tag of the top-level block
	sys     bool   // block has class "sys" or is a table / sys-box
	text    []rune
	startAt []int // UTF-16 offset in the block's textContent where each rune starts
	endAt   []int // ... and where it ends (synthetic runes are zero-width)

	kind   lineKind
	status bool // part of a "Label: value" sheet
	frame  bool // a separator that borders a System box
}

type lineKind int

const (
	lineProse lineKind = iota
	lineTitle
	lineSystem
	lineNote
	lineBreak // scene break: ***, ———, <hr>
	lineBeat  // a silent "..." paragraph
	lineDecor // nothing to say, no pause of its own (a lone kaomoji)
	lineDup   // repeats the chapter title
)

var blockLike = map[string]bool{"p": true, "div": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "blockquote": true, "pre": true, "table": true, "ul": true, "ol": true,
	"figure": true, "figcaption": true, "caption": true, "thead": true, "tbody": true, "tfoot": true, "center": true}

// Build makes the narration script for one cleaned chapter fragment (the
// contents of chapters/NNNN.html or NNNN.en.html).
func Build(fragment string, o Options) (*Script, error) {
	ctx := &html.Node{Type: html.ElementNode, Data: "article", DataAtom: atom.Article}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), ctx)
	if err != nil {
		return nil, err
	}
	var lines []*line
	block := 0
	for _, n := range nodes {
		if n.Type != html.ElementNode {
			continue // the browser's element children skip bare text too
		}
		lines = append(lines, blockLines(n, block)...)
		block++
	}
	classify(lines, o.Title)
	findStatusSheets(lines)
	markFrames(lines)
	return assemble(lines, o), nil
}

// ---- HTML -> lines -----------------------------------------------------------

func blockLines(root *html.Node, block int) []*line {
	tag := root.Data
	sys := hasClass(root, "sys") || hasClass(root, "sys-box") || tag == "table"
	var out []*line
	cur := &line{block: block, tag: tag, sys: sys}
	pos := 0
	flush := func() {
		if len(strings.TrimSpace(string(cur.text))) > 0 || tag == "hr" {
			out = append(out, cur)
		}
		cur = &line{block: block, tag: tag, sys: sys}
	}
	addSynthetic := func(s string) {
		for _, r := range s {
			cur.text = append(cur.text, r)
			cur.startAt = append(cur.startAt, pos)
			cur.endAt = append(cur.endAt, pos)
		}
	}
	var walk func(n *html.Node, silent bool)
	walk = func(n *html.Node, silent bool) {
		switch n.Type {
		case html.TextNode:
			for _, r := range n.Data {
				w := utf16.RuneLen(r)
				if w < 0 {
					w = 1
				}
				if !silent {
					if r == '\n' || r == '\r' || r == '\t' {
						r = ' '
					}
					cur.text = append(cur.text, r)
					cur.startAt = append(cur.startAt, pos)
					cur.endAt = append(cur.endAt, pos+w)
				}
				pos += w
			}
			return
		case html.ElementNode:
			switch n.Data {
			case "br":
				flush()
				return
			case "rt", "rp":
				silent = true // ruby readings: shown, not read twice
			case "td", "th":
				if len(strings.TrimSpace(string(cur.text))) > 0 {
					addSynthetic(": ")
				}
			}
			isBlock := n != root && blockLike[n.Data]
			if isBlock {
				flush()
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, silent)
			}
			if isBlock {
				flush()
			}
		}
	}
	if tag == "hr" {
		out = append(out, &line{block: block, tag: tag, kind: lineBreak})
		return out
	}
	walk(root, false)
	flush()
	return out
}

func hasClass(n *html.Node, c string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, f := range strings.Fields(a.Val) {
				if f == c {
					return true
				}
			}
		}
	}
	return false
}

// ---- classification ----------------------------------------------------------

var (
	noteRe  = regexp.MustCompile(`(?i)^[\s(\[]*(a/n\b|a\.n\.|author'?s?\s*notes?\b|t/n\b|tl\s*notes?\b|tl\s*:|tn\s*:|translator'?s?\s*notes?\b|editor'?s?\s*notes?\b|e/n\b|pr\s*notes?\b)`)
	promoRe = regexp.MustCompile(`(?i)(patreon\.com|bpatreonb|ko-?fib|discord\.gg|buymeacoffee|paypal\.me|` +
		`b(vote|gift|send|throw)b.{0,40}b(power\s*stones?|golden\s*tickets?|stones|tickets)b|` +
		`b(power\s*stones?|golden\s*tickets?)b.{0,60}b(vote|please|thanks?|appreciate|support)b|` +
		`support\s+(me|the\s+author|my\s+work)\s+(on|at|by)b)`)
	beatRe  = regexp.MustCompile(`^[\s"'“”‘’]*(\.\s*){2,}[\s"'“”‘’.]*$|^[\s"'“”‘’]*…+[\s"'“”‘’]*$`)
	alnumRe = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	chapPre = regexp.MustCompile(`(?i)^(chapter|ch|episode|ep)\s*0*`)
)

func classify(lines []*line, title string) {
	titleKey := key(title)
	seenTitle := false
	headingKey := ""
	firstText := true
	for _, l := range lines {
		if l.kind == lineBreak {
			continue
		}
		t := strings.TrimSpace(string(l.text))
		switch {
		case !hasLetterOrDigit(t):
			switch {
			case beatRe.MatchString(t):
				l.kind = lineBeat
			case isSeparator(t):
				l.kind = lineBreak
			default:
				l.kind = lineDecor
			}
			continue
		case firstText && (isHeading(l.tag) || (titleKey != "" && sameTitle(key(t), titleKey))):
			l.kind = lineTitle
			seenTitle = true
			headingKey = key(t)
		case seenTitle && (sameTitle(key(t), titleKey) || sameTitle(key(t), headingKey)):
			l.kind = lineDup
		case noteRe.MatchString(t) || (len(t) < 400 && promoRe.MatchString(t)):
			l.kind = lineNote
		case l.sys:
			l.kind = lineSystem
		default:
			l.kind = lineProse
		}
		firstText = false
	}
}

func isHeading(tag string) bool {
	return len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6'
}

func key(s string) string { return strings.ToLower(alnumRe.ReplaceAllString(s, "")) }

func sameTitle(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || chapPre.ReplaceAllString(a, "") == chapPre.ReplaceAllString(b, "")
}

func isSeparator(t string) bool {
	n := 0
	for _, r := range t {
		if strings.ContainsRune("*-—–_~=#+×◇◆○●•·∗⁂☆★✦✧❖♦♢※", r) || (r >= 0x2500 && r <= 0x257F) {
			n++
		}
	}
	return n >= 3
}

func hasLetterOrDigit(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

// ---- status sheets -----------------------------------------------------------

var labelValue = regexp.MustCompile(`^[\p{L}][\p{L}\p{N}' ()/+&.\-]{0,38}?\s*(:|\s[-–—]\s)\s*\S`)

// statLine is a short "Label: value" line with no sentence ending, as in
//
//	Strength - 1
//	Job Class: (N/A)
func statLine(t string) bool {
	rs := []rune(t)
	if len(rs) > 70 || !labelValue.MatchString(t) {
		return false
	}
	last := rs[len(rs)-1]
	return !strings.ContainsRune(".!?…\"”'’", last) || strings.HasSuffix(t, "...")
}

// headerLine is a short Title Case line with no sentence ending: the name at
// the top of a sheet ("Alex Stratos", "Set Bonus Effects").
func headerLine(t string) bool {
	rs := []rune(t)
	if len(rs) > 40 || strings.ContainsAny(t, ".!?\"“”") {
		return false
	}
	words := strings.Fields(t)
	if len(words) == 0 || len(words) > 5 {
		return false
	}
	for _, w := range words {
		r := []rune(w)[0]
		if unicode.IsLetter(r) && !unicode.IsUpper(r) && len(w) > 3 {
			return false
		}
	}
	return true
}

// findStatusSheets marks runs of status-sheet lines as System lines.
// Sites rarely tag these; they are plain <p>s between ****** rules.
func findStatusSheets(lines []*line) {
	i := 0
	for i < len(lines) {
		if lines[i].kind != lineProse && lines[i].kind != lineSystem {
			i++
			continue
		}
		j, stats, sys := i, 0, 0
		for j < len(lines) {
			l := lines[j]
			t := strings.TrimSpace(string(l.text))
			if l.kind == lineSystem {
				sys++
			} else if l.kind == lineProse && statLine(t) {
				stats++
			} else if !(l.kind == lineProse && headerLine(t)) {
				break
			}
			j++
		}
		if stats >= 3 || (stats >= 2 && sys >= 1) {
			for k := i; k < j; k++ {
				lines[k].kind = lineSystem
				lines[k].status = true
			}
		}
		if j == i {
			j++
		}
		i = j
	}
}

// markFrames turns separators that border a System box into frames: a short
// pause, not a scene break.
func markFrames(lines []*line) {
	for i, l := range lines {
		if l.kind != lineBreak {
			continue
		}
		prev := prevSpoken(lines, i)
		next := nextSpoken(lines, i)
		if (prev >= 0 && lines[prev].kind == lineSystem) || (next >= 0 && lines[next].kind == lineSystem) {
			l.frame = true
		}
	}
}

func spoken(k lineKind) bool {
	return k == lineProse || k == lineTitle || k == lineSystem || k == lineNote
}

func prevSpoken(lines []*line, i int) int {
	for k := i - 1; k >= 0; k-- {
		if spoken(lines[k].kind) {
			return k
		}
		if lines[k].kind == lineBreak || lines[k].kind == lineBeat {
			return -1
		}
	}
	return -1
}

func nextSpoken(lines []*line, i int) int {
	for k := i + 1; k < len(lines); k++ {
		if spoken(lines[k].kind) {
			return k
		}
		if lines[k].kind == lineBreak || lines[k].kind == lineBeat {
			return -1
		}
	}
	return -1
}

// ---- lines -> segments -------------------------------------------------------

func assemble(lines []*line, o Options) *Script {
	s := &Script{Version: Version, Chapter: o.Chapter, Title: o.Title}
	pending := PauseNone
	var prevLine *line
	box := 0
	hasTitle := false
	for _, l := range lines {
		if l.kind == lineTitle {
			hasTitle = true
		}
	}
	if !hasTitle && strings.TrimSpace(o.Title) != "" {
		if sp := normalize.Title(o.Title, o.Normalize); sp != "" {
			s.Segments = append(s.Segments, Segment{Kind: KindTitle, Speaker: SpeakerNarrator, Block: -1,
				Text: o.Title, Spoken: sp})
			pending = PauseTitle
		}
	}
	add := func(seg Segment, l *line) int {
		seg.ID = len(s.Segments)
		if n := len(s.Segments); n > 0 {
			prev := &s.Segments[n-1]
			prev.Pause = Longer(boundary(prev, &seg, prevLine == l), pending)
		}
		pending = PauseNone
		prevLine = l
		s.Segments = append(s.Segments, seg)
		return seg.ID
	}
	for _, l := range lines {
		switch l.kind {
		case lineBreak:
			if l.frame {
				pending = Longer(pending, PauseSystem)
			} else {
				pending = Longer(pending, PauseScene)
			}
			continue
		case lineBeat:
			pending = Longer(pending, PauseBeat)
			continue
		case lineDecor, lineDup:
			continue
		}
		switch l.kind {
		case lineTitle:
			a, b := trimRange(l.text, 0, len(l.text))
			if sp := normalize.Title(string(l.text[a:b]), o.Normalize); sp != "" {
				add(Segment{Kind: KindTitle, Speaker: SpeakerNarrator, Block: l.block,
					Start: l.startAt[a], End: l.endAt[b-1], Text: string(l.text[a:b]), Spoken: sp}, l)
				pending = PauseTitle
			}
			continue
		case lineSystem:
			// A new box starts after anything that isn't a System line, and
			// after any rule or beat (two pop-ups framed separately).
			if n := len(s.Segments); n == 0 || s.Segments[n-1].Kind != KindSystem || pending != PauseNone {
				box++
				s.Boxes = append(s.Boxes, Box{ID: box, First: len(s.Segments)})
			}
		}
		ranges := [][2]int{{0, len(l.text)}}
		if l.kind != lineSystem || len(l.text) > 200 {
			ranges = splitSentences(l.text)
		}
		quoted := quoteMask(l.text)
		for _, r := range ranges {
			a, b := trimRange(l.text, r[0], r[1])
			if a >= b {
				continue
			}
			src := string(l.text[a:b])
			sp := normalize.Text(src, o.Normalize)
			if sp == "" {
				continue
			}
			seg := Segment{Speaker: SpeakerNarrator, Block: l.block, Start: l.startAt[a], End: l.endAt[b-1],
				Text: src, Spoken: sp}
			switch l.kind {
			case lineSystem:
				seg.Kind, seg.Speaker, seg.Box = KindSystem, SpeakerSystem, box
			case lineNote:
				seg.Kind, seg.Speaker = KindNote, SpeakerNote
			default:
				seg.Kind = KindProse
				if mostlyQuoted(l.text[a:b], quoted[a:b]) {
					seg.Kind = KindDialogue
				}
			}
			id := add(seg, l)
			if l.kind == lineSystem {
				bx := &s.Boxes[len(s.Boxes)-1]
				bx.Last = id
				bx.Lines++
				bx.IsStatus = bx.IsStatus || l.status
			}
		}
	}
	if n := len(s.Segments); n > 0 {
		s.Segments[n-1].Pause = PauseEnd
	}
	// Drop boxes whose lines all normalised to nothing.
	kept := s.Boxes[:0]
	for _, b := range s.Boxes {
		if b.Lines > 0 {
			kept = append(kept, b)
		}
	}
	s.Boxes = kept
	return s
}

// boundary is the pause between two consecutive segments.
func boundary(a, b *Segment, sameLine bool) Pause {
	switch {
	case a.Kind == KindTitle:
		return PauseTitle
	case (a.Kind == KindSystem) != (b.Kind == KindSystem):
		return PauseSystem
	case a.Kind == KindSystem && b.Kind == KindSystem:
		if a.Box != b.Box {
			return PauseSystem
		}
		if sameLine {
			return PauseSentence
		}
		return PauseLine
	case !sameLine:
		return PauseParagraph
	case (a.Kind == KindDialogue) != (b.Kind == KindDialogue):
		return PauseSpeaker
	}
	return PauseSentence
}

func trimRange(rs []rune, a, b int) (int, int) {
	for a < b && unicode.IsSpace(rs[a]) {
		a++
	}
	for b > a && unicode.IsSpace(rs[b-1]) {
		b--
	}
	return a, b
}

// quoteMask marks the runes of rs that are inside double quotes.
func quoteMask(rs []rune) []bool {
	m := make([]bool, len(rs))
	in := false
	for i, r := range rs {
		switch r {
		case '“':
			in = true
		case '”':
			m[i] = true
			in = false
			continue
		case '"':
			if in {
				m[i] = true
				in = false
				continue
			}
			in = true
		}
		m[i] = in
	}
	return m
}

func mostlyQuoted(rs []rune, mask []bool) bool {
	letters, in := 0, 0
	for i, r := range rs {
		if unicode.IsLetter(r) {
			letters++
			if mask[i] {
				in++
			}
		}
	}
	return letters > 0 && in*2 >= letters
}
