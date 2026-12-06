// Package normalize turns one sentence of chapter text into the words a
// text-to-speech voice should say. Web-novel and LitRPG text is full of things
// voices read badly or skip: "Lv. 45", "STR: 15 → 17", "HP 120/150", "(N/A)",
// kaomoji, box-drawing lines, "AAAAAARGH!!!!", shouted ALL-CAPS runs and
// acronyms. The rules are deterministic and run in a fixed order, so the same
// line always sounds the same on every engine and platform.
package normalize

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Options tunes normalization.
type Options struct {
	// Known reports whether a lower-case word is a real word the voice knows
	// (it is in the Kokoro lexicon, or the novel has a pronunciation for
	// it), on top of the built-in list of common and short words.
	Known func(word string) bool
}

// Text normalizes s for speech. It returns "" when nothing in s should be
// spoken (a decoration line, a lone kaomoji).
func Text(s string, o Options) string {
	s = cleanup(vulgarFractions(s))
	s = notation(s)
	s = arrowRe.ReplaceAllString(s, " to ")
	s = dropDecor(s)
	s = litrpg(s)
	s = punctuation(s)
	s = caps(s, o)
	s = repeats(s, o)
	s = numbers(s)
	s = tidy(s)
	if !hasLetterOrDigit(s) {
		return ""
	}
	return s
}

// Title normalizes a chapter title for its spoken announcement:
// "Chapter 300: The Superior Race [Part 2]" -> "Chapter three hundred. The
// Superior Race, part two."
func Title(s string, o Options) string {
	s = cleanup(s)
	s = titlePart.ReplaceAllString(s, ", part $1")
	s = titleNum.ReplaceAllString(s, "$1 $2. ")
	return Text(s, o)
}

var (
	titlePart = regexp.MustCompile(`(?i)\s*[\[(]\s*(?:part\s*)?(\d+)\s*[\])]\s*$`)
	titleNum  = regexp.MustCompile(`(?i)^\s*(chapter|ch\.?|episode|ep\.?|volume|vol\.?)\s*(\d+)\s*[:.\-–—]+\s*`)
)

// ---- 1. Unicode cleanup ------------------------------------------------------

var quoteMap = strings.NewReplacer(
	"‘", "'", "’", "'", "‚", "'", "‛", "'", "′", "'",
	"“", `"`, "”", `"`, "„", `"`, "‟", `"`, "″", `"`, "«", `"`, "»", `"`,
	"…", "...", " ", " ", "　", " ",
)

func cleanup(s string) string {
	s = norm.NFKC.String(s)
	s = quoteMap.Replace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0x00AD, r >= 0x200B && r <= 0x200F, r == 0x2060, r == 0xFEFF,
			r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0000 && r <= 0xE007F:
			// soft hyphen, zero-width, direction marks, variation selectors
		case unicode.Is(unicode.Mn, r):
			// combining marks: keep only when they decorate a letter (é from NFKC
			// is already precomposed, so leftovers here are kaomoji parts)
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 2. Decorations: kaomoji, emoji, box drawing ----------------------------

var (
	// A parenthesised group with no real word in it is a kaomoji: (*_*) (╯°□°)╯
	// (૭ ｡•̀ ᵕ •́｡ )૭. A digit glued after it is an arm ("(*_*)7").
	parenGroup = regexp.MustCompile(`[<\[]?\(([^()]{0,40})\)[^\s\p{L}\p{N}]{0,3}\d?[>\]]?`)
	wordRun    = regexp.MustCompile(`[A-Za-z]{2,}`)
	naRe       = regexp.MustCompile(`\(\s*N\s*/\s*A\s*\)|\bN/A\b`)
)

func dropDecor(s string) string {
	s = naRe.ReplaceAllString(s, "none")
	s = parenGroup.ReplaceAllStringFunc(s, func(m string) string {
		inner := parenGroup.FindStringSubmatch(m)[1]
		if wordRun.MatchString(inner) || isNumberish(inner) {
			return m
		}
		return " "
	})
	// Tokens built from underscores or carets are faces: T___T ^_^ -_- o_O
	fields := strings.Fields(s)
	kept := fields[:0]
	for _, f := range fields {
		if strings.Contains(f, "_") || strings.Contains(f, "^") {
			continue
		}
		kept = append(kept, f)
	}
	s = strings.Join(kept, " ")
	// Drop symbols nobody says: emoji, box drawing, shapes, private use.
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0x2500 && r <= 0x25FF, // box drawing, block elements, geometric shapes
			r >= 0x2600 && r <= 0x27BF && r != 0x2192, // misc symbols, dingbats
			r >= 0x1F000,               // emoji and pictographs
			r >= 0xE000 && r <= 0xF8FF, // private use
			unicode.Is(unicode.Sk, r) && r != '^',
			unicode.Is(unicode.So, r),
			unicode.IsDigit(r) && r > 127: // non-ASCII digits are kaomoji arms: ૭
			b.WriteByte(' ')
		case unicode.IsLetter(r) && !isLatinish(r) && !unicode.Is(unicode.Han, r) &&
			!unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Cyrillic, unicode.Greek):
			// Odd scripts in English text are kaomoji parts (૭ ᵔ ˶ ₍).
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isLatinish(r rune) bool { return r < 0x250 || unicode.Is(unicode.Latin, r) }

func isNumberish(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(unicode.IsDigit(r) || strings.ContainsRune("+-%.,/ :x×", r)) {
			return false
		}
	}
	return strings.IndexFunc(s, unicode.IsDigit) >= 0
}

// ---- 3. LitRPG notation ------------------------------------------------------

var statNames = map[string]string{
	"STR": "Strength", "AGI": "Agility", "INT": "Intelligence", "VIT": "Vitality", "DEX": "Dexterity",
	"LUK": "Luck", "LCK": "Luck", "CON": "Constitution", "WIS": "Wisdom", "CHA": "Charisma",
	"SPD": "Speed", "DEF": "Defense", "ATK": "Attack", "MAG": "Magic", "END": "Endurance",
	"PER": "Perception", "SPI": "Spirit", "MATK": "Magic Attack", "MDEF": "Magic Defense",
}

var (
	levelRe     = regexp.MustCompile(`\b(?:Lv|LV|Lvl|LVL|lvl|lv)\.?\s*(\d)`)
	statAfter   = regexp.MustCompile(`\b(STR|AGI|INT|VIT|DEX|LUK|LCK|CON|WIS|CHA|SPD|DEF|ATK|MAG|END|PER|SPI|MATK|MDEF)(\s*[:=]?\s*[+\-]?\d)`)
	statBefore  = regexp.MustCompile(`([+\-]?\d+%?\s*)(STR|AGI|INT|VIT|DEX|LUK|LCK|CON|WIS|CHA|SPD|DEF|ATK|MAG|END|PER|SPI|MATK|MDEF)\b`)
	gradeTag    = regexp.MustCompile(`\[\s*([A-Z]{1,3}\+{0,2}|EX|SSS|UR|SSR|SR)\s*\]`)
	rankRe      = regexp.MustCompile(`\b([A-Z]{1,3}\+{0,2})-(Rank|Grade|Class|Tier|rank|grade|class|tier)\b`)
	arrowRe     = regexp.MustCompile(`\s*(?:-+>|→|=+>|⇒|➜|➔|⟶)\s*`)
	statDash    = regexp.MustCompile(`^\s*([A-Z][A-Za-z' ]{0,28}?)\s+[-–—]\s+([+\-]?\d[\d,.%]*|none|None)\s*$`)
	noteAbbrev  = strings.NewReplacer("A/N", "Author's note", "T/N", "Translator's note", "TL/N", "Translator's note", "E/N", "Editor's note")
	ratioRe     = regexp.MustCompile(`(\d[\d,]*)\s*/\s*(\d[\d,]*)`)
	wordSlash   = regexp.MustCompile(`\b([A-Za-z]+)\s*/\s*([A-Za-z]+)\b`)
	timesPre    = regexp.MustCompile(`(^|[\s(])[xX×]\s?(\d)`)
	timesPost   = regexp.MustCompile(`(\d)\s?[xX×](\s|$|[.,!?)])`)
	percentRe   = regexp.MustCompile(`(\d)\s*%`)
	plusRe      = regexp.MustCompile(`\+\s?(\d)`)
	minusRe     = regexp.MustCompile(`(^|[\s(:])[-−]\s?(\d)`)
	hashNumRe   = regexp.MustCompile(`#\s?(\d)`)
	dollarRe    = regexp.MustCompile(`\$\s?(\d[\d,]*(?:\.\d+)?)`)
	romanRe     = regexp.MustCompile(`\b([A-Z][a-z]+|[A-Z]{2,})\s+(XX|XIX|XVIII|XVII|XVI|XV|XIV|XIII|XII|XI|X|IX|VIII|VII|VI|V|IV|III|II)\b`)
	rangeDashRe = regexp.MustCompile(`(\d)\s*[–—-]\s*(\d)`)
)

var romanVal = map[string]int{"II": 2, "III": 3, "IV": 4, "V": 5, "VI": 6, "VII": 7, "VIII": 8, "IX": 9, "X": 10,
	"XI": 11, "XII": 12, "XIII": 13, "XIV": 14, "XV": 15, "XVI": 16, "XVII": 17, "XVIII": 18, "XIX": 19, "XX": 20}

func litrpg(s string) string {
	s = noteAbbrev.Replace(s)
	// "Strength - 1" in a status sheet is "Strength: 1".
	if len(s) <= 64 {
		s = statDash.ReplaceAllString(s, "$1: $2")
	}
	s = levelRe.ReplaceAllString(s, "Level $1")
	s = statAfter.ReplaceAllStringFunc(s, func(m string) string {
		sm := statAfter.FindStringSubmatch(m)
		return statNames[sm[1]] + sm[2]
	})
	s = statBefore.ReplaceAllStringFunc(s, func(m string) string {
		sm := statBefore.FindStringSubmatch(m)
		return sm[1] + statNames[sm[2]]
	})
	s = gradeTag.ReplaceAllStringFunc(s, func(m string) string {
		return " " + spellLetters(gradeTag.FindStringSubmatch(m)[1]) + " "
	})
	s = rankRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := rankRe.FindStringSubmatch(m)
		return spellLetters(sm[1]) + " " + strings.ToLower(sm[2])
	})
	s = romanRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := romanRe.FindStringSubmatch(m)
		// "Chapter V" and "Fireball III" are numbers; "I" alone never is.
		return sm[1] + " " + strconv.Itoa(romanVal[sm[2]])
	})
	s = standaloneRoman(s)
	s = rangeDashRe.ReplaceAllString(s, "$1 to $2")
	s = ratioRe.ReplaceAllString(s, "$1 of $2")
	s = wordSlash.ReplaceAllString(s, "$1 or $2")
	s = timesPre.ReplaceAllString(s, "${1}times $2")
	s = timesPost.ReplaceAllString(s, "$1 times$2")
	s = percentRe.ReplaceAllString(s, "$1 percent")
	s = plusRe.ReplaceAllString(s, "plus $1")
	s = minusRe.ReplaceAllString(s, "${1}minus $2")
	s = hashNumRe.ReplaceAllString(s, "number $1")
	s = dollarRe.ReplaceAllString(s, "$1 dollars")
	s = strings.ReplaceAll(s, "&", " and ")
	s = strings.ReplaceAll(s, "@", " at ")
	return s
}

// spellLetters reads a code letter by letter: "SSS" -> "S S S", "A+" -> "A plus".
func spellLetters(code string) string {
	var parts []string
	for _, r := range code {
		if r == '+' {
			parts = append(parts, "plus")
		} else {
			parts = append(parts, string(unicode.ToUpper(r)))
		}
	}
	return strings.Join(parts, " ")
}

// ---- 4. Punctuation ----------------------------------------------------------

var (
	multiBang    = regexp.MustCompile(`[!?]*\?[!?]*!+[!?]*|[!?]*![!?]*\?+[!?]*`)
	multiBangOne = regexp.MustCompile(`!{2,}`)
	multiQ       = regexp.MustCompile(`\?{2,}`)
	dots         = regexp.MustCompile(`\.{2,}`)
	commas       = regexp.MustCompile(`,{2,}`)
	dashes       = regexp.MustCompile(`\s*(?:—+|–+|-{2,}|―+)\s*`)
	spacedHyphen = regexp.MustCompile(`\s+-\s+`)
	frames       = strings.NewReplacer("[", " ", "]", " ", "【", " ", "】", " ", "〔", " ", "〕", " ",
		"「", " ", "」", " ", "『", " ", "』", " ", "<", " ", ">", " ", "{", " ", "}", " ",
		"*", " ", "~", " ", "|", " ", "=", " ", "•", ", ", "·", " ", "_", " ", "^", " ", "\\", " ")
	edgeFrame  = regexp.MustCompile(`^[\s\[【〔「『<{]+|[\s\]】〕」』>}]+$`)
	innerOpen  = regexp.MustCompile(`\s*[\[【〔{]\s*`)
	innerClose = regexp.MustCompile(`\s*[\]】〕}]\s*`)
	parenEdgeL = regexp.MustCompile(`(^|["'])\s*\(\s*`)
	parenEdgeR = regexp.MustCompile(`\s*\)\s*([.!?]*["']|[.!?]*\s*$)`)
	parenOpen  = regexp.MustCompile(`\s*\(\s*`)
	parenClose = regexp.MustCompile(`\s*\)\s*`)
)

// censored swear words: "f*ck", "sh*t". Authors star them out; a voice
// would say "f ck". Unknown ones just lose the stars.
var (
	censorRe = regexp.MustCompile(`\b(\p{L}+)[*#@$%]+(\p{L}*)`)
	censored = map[string]string{"fck": "fuck", "fk": "fuck", "fcking": "fucking", "fcked": "fucked", "fcker": "fucker",
		"fking": "fucking", "fked": "fucked", "sht": "shit", "st": "shit", "bitch": "bitch", "btch": "bitch",
		"dmn": "damn", "dn": "damn", "bstard": "bastard", "ss": "ass", "hll": "hell", "crp": "crap"}
)

func uncensor(s string) string {
	return censorRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := censorRe.FindStringSubmatch(m)
		joined := sm[1] + sm[2]
		if w, ok := censored[strings.ToLower(joined)]; ok {
			if unicode.IsUpper([]rune(sm[1])[0]) {
				return strings.ToUpper(w[:1]) + w[1:]
			}
			return w
		}
		return joined
	})
}

func punctuation(s string) string {
	s = uncensor(s)
	s = multiBang.ReplaceAllString(s, "?!")
	s = multiBangOne.ReplaceAllString(s, "!")
	s = multiQ.ReplaceAllString(s, "?")
	s = dots.ReplaceAllString(s, "...")
	s = commas.ReplaceAllString(s, ",")
	s = dashes.ReplaceAllString(s, ", ")
	s = spacedHyphen.ReplaceAllString(s, ", ")
	// System frames around the whole line go; brackets inside it are a pause.
	s = edgeFrame.ReplaceAllString(s, "")
	s = innerOpen.ReplaceAllString(s, ", ")
	s = innerClose.ReplaceAllString(s, ", ")
	s = frames.Replace(s)
	// Brackets around a whole line or quote are just dropped; inside a
	// sentence they become a short pause.
	s = parenEdgeL.ReplaceAllString(s, "$1")
	s = parenEdgeR.ReplaceAllString(s, "$1")
	s = parenOpen.ReplaceAllString(s, ", ")
	s = parenClose.ReplaceAllString(s, ", ")
	return s
}

// ---- 5. Capitals: shouting vs acronyms ---------------------------------------

// acronyms are read letter by letter (or as given) wherever they appear.
var acronyms = map[string]string{
	"HP": "H P", "MP": "M P", "SP": "S P", "AP": "A P", "XP": "X P", "EXP": "E X P", "EP": "E P",
	"NPC": "N P C", "NPCS": "N P Cs", "AOE": "A O E", "PVP": "P V P", "PVE": "P V E", "DPS": "D P S",
	"MMO": "M M O", "MMORPG": "M M O R P G", "RPG": "R P G", "VRMMO": "V R M M O", "VR": "V R", "AR": "A R",
	"GM": "G M", "AI": "A I", "ID": "I D", "TV": "T V", "DNA": "D N A", "CEO": "C E O", "VIP": "V I P",
	"MVP": "M V P", "UK": "U K", "USA": "U S A", "US": "U S", "PK": "P K", "CD": "C D", "QTE": "Q T E",
	"ATM": "A T M", "OK": "okay", "PS": "P S", "GPS": "G P S", "CCTV": "C C T V", "SUV": "S U V",
	"KO": "K O", "LOL": "L O L", "OMG": "O M G", "IQ": "I Q", "EQ": "E Q", "FPS": "F P S",
	"FBI": "F B I", "CIA": "C I A", "UN": "U N", "EU": "E U", "POV": "P O V",
	"RIP": "R I P", "ICU": "I C U", "UFO": "U F O", "AFK": "A F K", "RTS": "R T S",
	"NATO": "Nato", "NASA": "Nasa",
}

// mixedAcronyms keep their casing in text: PvP, AoE.
var mixedAcronyms = map[string]string{"PhD": "P H D", "PvP": "P V P", "PvE": "P V E", "AoE": "A O E", "NPCs": "N P Cs", "MPs": "M Ps", "HPs": "H Ps"}

var wordTok = regexp.MustCompile(`[A-Za-z][A-Za-z']*`)

func isAllCaps(w string) bool {
	letters := 0
	for _, r := range w {
		if unicode.IsLetter(r) {
			letters++
			if !unicode.IsUpper(r) {
				return false
			}
		}
	}
	return letters > 0
}

func caps(s string, o Options) string {
	locs := wordTok.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	words := make([]string, len(locs))
	for i, l := range locs {
		words[i] = s[l[0]:l[1]]
	}
	// shouted[i]: part of a run of 2+ all-caps words ("ANY FAVOR"), or of a
	// mostly-caps sentence.
	shouted := make([]bool, len(words))
	capsCount := 0
	for i, w := range words {
		if isAllCaps(w) && len(w) > 1 {
			capsCount++
			if (i > 0 && isAllCaps(words[i-1]) && words[i-1] != "I") ||
				(i+1 < len(words) && isAllCaps(words[i+1]) && words[i+1] != "I" && len(words[i+1]) > 1) {
				shouted[i] = true
			}
		}
	}
	allShout := capsCount >= 3 && capsCount*10 >= len(words)*7
	// A lone capital word shouted on its own ("AGH!", "STOP!") is a cry,
	// not an acronym.
	if len(words) == 1 && strings.Contains(s, "!") {
		allShout = true
	}
	for i, l := range locs {
		shouted[i] = shouted[i] || allShout || calledName(s, l[0], l[1])
		if words[i] == "US" && !shouted[i] {
			prevWord, next := "", ""
			if i > 0 {
				prevWord = strings.ToLower(words[i-1])
			}
			if i+1 < len(words) {
				next = words[i+1]
			}
			shouted[i] = !countryUS(prevWord, next)
		}
	}
	var b strings.Builder
	prev := 0
	for i, l := range locs {
		b.WriteString(s[prev:l[0]])
		b.WriteString(capWord(words[i], shouted[i], o))
		prev = l[1]
	}
	b.WriteString(s[prev:])
	return b.String()
}

// calledName: a capital word shouted at someone, which is a name and not
// an acronym: "KAI, run!" at the start, or "Watch out, KAI!".
func calledName(s string, a, b int) bool {
	w := s[a:b]
	if len(w) < 3 || len(w) > 4 || !isAllCaps(w) || acronyms[w] != "" || !strings.Contains(s[b:], "!") ||
		!strings.ContainsAny(w, "AEIOUY") || strings.Trim(w, "AEIOU") == "" {
		return false
	}
	before, after := strings.Trim(s[:a], ` "'`), s[b:]
	return (before == "" || strings.HasSuffix(before, "!")) && strings.HasPrefix(after, ",") ||
		strings.HasSuffix(before, ",") && strings.HasPrefix(after, "!")
}

// countryUS tells the country ("the US", "US soldiers") from "Help US!".
func countryUS(prev, next string) bool {
	switch prev {
	case "the", "a", "an":
		return true
	}
	if next != "" && next[0] >= 'A' && next[0] <= 'Z' && !isAllCaps(next) {
		return true // "US Army"
	}
	switch next {
	case "dollar", "dollars", "government", "military", "army", "navy", "president", "citizen", "citizens",
		"soldier", "soldiers", "troops", "states", "base", "market", "economy", "side", "team", "server", "servers":
		return true
	}
	return false
}

func capWord(w string, shouting bool, o Options) string {
	if v, ok := mixedAcronyms[w]; ok {
		return v
	}
	if strings.HasSuffix(w, "'s") && isAllCaps(w[:len(w)-2]) && len(w) > 3 {
		return capWord(w[:len(w)-2], shouting, o) + "'s"
	}
	if !isAllCaps(w) || w == "I" || w == "A" {
		return w
	}
	lw := strings.ToLower(w)
	if shouting && commonWords[lw] {
		return lw
	}
	base := strings.TrimSuffix(w, "'S")
	if v, ok := acronyms[base]; ok {
		if base != w {
			return v + "'s"
		}
		return v
	}
	if shouting || len(w) >= 5 || known(lw, o) {
		return lw
	}
	// A short unknown capital word in a calm sentence is an acronym: "ELO".
	if strings.ContainsRune(w, '\'') {
		return lw
	}
	return spellLetters(w)
}

func known(w string, o Options) bool {
	if o.Known != nil && o.Known(w) {
		return true
	}
	return commonWords[w]
}

// ---- 6. Repeated letters -----------------------------------------------------

func repeats(s string, o Options) string {
	return wordTok.ReplaceAllStringFunc(s, func(w string) string {
		rs := []rune(w)
		hasRun := false
		for i := 2; i < len(rs); i++ {
			if unicode.ToLower(rs[i]) == unicode.ToLower(rs[i-1]) && unicode.ToLower(rs[i]) == unicode.ToLower(rs[i-2]) {
				hasRun = true
				break
			}
		}
		if !hasRun {
			return w
		}
		two, one := collapse(rs, 2), collapse(rs, 1)
		// Double letters first: "Goood" is "good", not "god". Short cries
		// keep their usual spelling ("Ahhh" is "Ah").
		if cries[strings.ToLower(one)] {
			return one
		}
		if known(strings.ToLower(two), o) {
			return two
		}
		if known(strings.ToLower(one), o) {
			return one
		}
		// "AAAAAA" -> "Aah"; a lone vowel pair reads better with an h.
		lt := strings.ToLower(two)
		if len(lt) == 2 && lt[0] == lt[1] && strings.ContainsRune("aeiou", rune(lt[0])) {
			return two[:1] + strings.ToLower(two[1:2]) + "h"
		}
		return two
	})
}

var cries = map[string]bool{"ah": true, "eh": true, "ha": true, "hm": true, "oh": true, "ow": true, "uh": true, "um": true}

func collapse(rs []rune, keep int) string {
	var b strings.Builder
	run := 0
	for i, r := range rs {
		if i > 0 && unicode.ToLower(r) == unicode.ToLower(rs[i-1]) {
			run++
		} else {
			run = 1
		}
		if run <= keep {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 7. Numbers --------------------------------------------------------------

var (
	ordinalRe = regexp.MustCompile(`\b(\d{1,9})(st|nd|rd|th)\b`)
	// A letter stuck to a number is said apart: "3D", "5v5", "A5".
	numLetter = regexp.MustCompile(`(\d)([A-Za-z])`)
	letterNum = regexp.MustCompile(`([A-Za-z])(\d)`)
	clockRe   = regexp.MustCompile(`\b([01]?\d|2[0-3]):([0-5]\d)\b`)
	yearRe    = regexp.MustCompile(`(?i)\b(in|since|year|of|by|until|before|after|from)\s+(1[5-9]\d\d|20\d\d)\b`)
	numberRe  = regexp.MustCompile(`\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?`)
)

func numbers(s string) string {
	s = ordinalRe.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseInt(ordinalRe.FindStringSubmatch(m)[1], 10, 64)
		return Ordinal(n)
	})
	s = numLetter.ReplaceAllString(s, "$1 $2")
	s = letterNum.ReplaceAllString(s, "$1 $2")
	s = clockRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := clockRe.FindStringSubmatch(m)
		h, _ := strconv.ParseInt(sm[1], 10, 64)
		mm, _ := strconv.ParseInt(sm[2], 10, 64)
		switch {
		case mm == 0:
			return Cardinal(h) + " o'clock"
		case mm < 10:
			return Cardinal(h) + " oh " + Cardinal(mm)
		}
		return Cardinal(h) + " " + Cardinal(mm)
	})
	s = yearRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := yearRe.FindStringSubmatch(m)
		y, _ := strconv.ParseInt(sm[2], 10, 64)
		return sm[1] + " " + Year(y)
	})
	return numberRe.ReplaceAllStringFunc(s, numberWords)
}

// ---- 8. Tidy -----------------------------------------------------------------

var (
	spaces       = regexp.MustCompile(`\s+`)
	spaceBefore  = regexp.MustCompile(`\s+([,.!?;:])`)
	commaRuns    = regexp.MustCompile(`,(\s*,)+`)
	commaStop    = regexp.MustCompile(`,\s*([.!?])`)
	stopComma    = regexp.MustCompile(`([.!?;:])\s*,`)
	leadingPunct = regexp.MustCompile(`^[\s,.;:!?'"\-–—•]+`)
	emptyQuotes  = regexp.MustCompile(`"\s*"|'\s+'`)
	colonEnd     = regexp.MustCompile(`[,;:]\s*$`)
	spaceQuote   = regexp.MustCompile(`([\p{L}\p{N}.,!?])\s+"(\s|$|[,.!?])`)
)

func tidy(s string) string {
	s = emptyQuotes.ReplaceAllString(s, " ")
	s = spaces.ReplaceAllString(s, " ")
	// A quote cut in half by a sentence split ("Ngh... | Mnh...") would leave
	// one stray mark; drop them all rather than confuse the voice.
	if strings.Count(s, `"`)%2 == 1 {
		s = strings.ReplaceAll(s, `"`, "")
	}
	s = spaceQuote.ReplaceAllString(s, `$1"$2`)
	s = spaceBefore.ReplaceAllString(s, "$1")
	s = commaRuns.ReplaceAllString(s, ",")
	s = commaStop.ReplaceAllString(s, "$1")
	s = stopComma.ReplaceAllString(s, "$1")
	s = strings.TrimSpace(s)
	// Leading punctuation is noise, except an opening quote before a word.
	if strings.HasPrefix(s, `"`) && len(s) > 1 && (unicode.IsLetter(rune(s[1])) || unicode.IsDigit(rune(s[1]))) {
		s = `"` + leadingPunct.ReplaceAllString(s[1:], "")
	} else if strings.HasPrefix(s, "...") && hasLetterOrDigit(s) {
		s = strings.TrimSpace(strings.TrimLeft(s, ". "))
	} else {
		s = leadingPunct.ReplaceAllString(s, "")
	}
	s = colonEnd.ReplaceAllString(s, ".")
	s = strings.TrimSpace(s)
	// Make sure a line ends like a sentence, so the voice's pitch falls.
	if s != "" {
		last := []rune(s)[len([]rune(s))-1]
		if unicode.IsLetter(last) || unicode.IsDigit(last) {
			s += "."
		} else if last == '"' || last == '\'' {
			inner := strings.TrimRight(s, `"'`)
			if inner != "" {
				l := []rune(inner)[len([]rune(inner))-1]
				if unicode.IsLetter(l) || unicode.IsDigit(l) {
					s = inner + "." + s[len(inner):]
				}
			}
		}
	}
	return s
}

func hasLetterOrDigit(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}
