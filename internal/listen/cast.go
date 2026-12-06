package listen

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/voicepack"
)

// Casting (Phase 5): who reads what.
//
//	narrator  the narrator reads everything, System boxes included
//	system    the narrator, and the System voice for System boxes (default)
//	full      characters speak their own lines (narrate.Attribute), in
//	          voices from cast.json or picked from a gender-matched pool
//
// Full cast needs Phonon's voices; with the phone's own voice it falls
// back to narrator and System.
const (
	CastNarrator = "narrator"
	CastSystem   = "system"
	CastFull     = "full"
)

// charPrefix marks a character speaker in a planned script ("char:soren").
const charPrefix = "char:"

const castFile = "cast.json"

// CastEntry is one character's voice in cast.json ("" = picked
// automatically).
type CastEntry struct {
	Key     string   `json:"key"` // lower-case first name: "soren"
	Name    string   `json:"name"`
	Voice   string   `json:"voice,omitempty"`
	Aliases []string `json:"aliases,omitempty"` // other keys that are the same person
}

type castData struct {
	Version    int         `json:"version"`
	Characters []CastEntry `json:"characters"`
}

// charKey turns a name as written into the key characters are cast by:
// its first word, lower case ("Soren Valmere" and "Soren" are one person).
func charKey(name string) string {
	f := strings.Fields(strings.ToLower(name))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func (r *Renderer) castPath(slug string) (string, error) { return r.Store.FilePath(slug, castFile) }

func loadCast(path string) castData {
	var c castData
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

// castFor is a novel's cast: key -> entry (aliases resolved to the entry).
func (r *Renderer) castFor(slug string) map[string]CastEntry {
	out := map[string]CastEntry{}
	p, err := r.castPath(slug)
	if err != nil {
		return out
	}
	for _, e := range loadCast(p).Characters {
		out[e.Key] = e
		for _, a := range e.Aliases {
			out[strings.ToLower(a)] = e
		}
	}
	return out
}

// ---- who's who: lines, a sample, a gender guess ---------------------------

// Character is the cast screen's view of one character.
type Character struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Lines  int    `json:"lines"`
	Gender string `json:"gender,omitempty"` // "f", "m" or "" (unsure)
	Sample string `json:"sample,omitempty"` // one of their lines, for previews
	Voice  string `json:"voice,omitempty"`  // cast.json
	Auto   string `json:"auto,omitempty"`   // the voice picked when Voice is ""
}

type castStats struct {
	mu sync.Mutex
	m  map[string]castStatsEntry
}

type castStatsEntry struct {
	key   string
	chars map[string]*Character
}

// Pronouns that point at the speaker of a tag or beat: subjects,
// reflexives and possessives. "him", and "her" after a preposition or verb
// ("looking at her", "told her"), usually point at the listener.
var (
	heRe  = regexp.MustCompile(`(?i)\b(he|his|himself)\b`)
	sheRe = regexp.MustCompile(`(?i)\b(she|hers|herself|her)\b`)
	toHer = regexp.MustCompile(`(?i)\b(at|to|toward|towards|with|for|from|on|behind|beside|near|past|over|under|by|about|into|onto|against|around|after|before|than|like|told|asked|gave|showed|let|made|helped|saw|watched|pulled|pushed|handed)\s+her\b`)
)

// sheCount counts pronouns for "she", without "her" as an object.
func sheCount(t string) int {
	return len(sheRe.FindAllString(t, -1)) - len(toHer.FindAllString(t, -1))
}

// The cast is learned from the novel's first statsSample chapters and the
// statsNear chapters up to the one being read, so characters who turn up
// late are known too.
const (
	statsSample = 40
	statsNear   = 30
)

// characters learns who speaks in a novel around chapter `around` (0: from
// its first chapters only).
func (r *Renderer) characters(b *library.Book, around int) map[string]*Character {
	var all []int
	for _, c := range b.Chapters {
		if Listenable(b, c) {
			all = append(all, c.Number)
		}
	}
	ids := all
	if len(ids) > statsSample {
		ids = append([]int(nil), all[:statsSample]...)
		at := -1
		for i, n := range all {
			if n <= around {
				at = i
			}
		}
		for i := max(statsSample, at-statsNear+1); i <= at; i++ {
			ids = append(ids, all[i])
		}
	}
	key := b.Slug + "|" + itoa(len(ids))
	if len(ids) > 0 {
		key += "|" + itoa(ids[len(ids)-1])
	}
	r.stats.mu.Lock()
	if e, ok := r.stats.m[b.Slug]; ok && e.key == key {
		r.stats.mu.Unlock()
		return e.chars
	}
	r.stats.mu.Unlock()
	chars := map[string]*Character{}
	names := map[string]map[string]int{}
	he, she := map[string]int{}, map[string]int{}
	for _, n := range ids {
		s := r.earlier.script(r, b, n)
		if s == nil {
			continue
		}
		who := narrate.Attribute(s)
		for _, seg := range s.Segments {
			name, ok := who[seg.ID]
			if !ok {
				continue
			}
			k := charKey(name)
			if k == "" {
				continue
			}
			c := chars[k]
			if c == nil {
				c = &Character{Key: k}
				chars[k] = c
				names[k] = map[string]int{}
			}
			c.Lines++
			names[k][name]++
			if c.Sample == "" {
				for _, p := range narrate.SplitQuoted(seg, "", r.normOpts(b.Slug)) {
					if p.Kind == narrate.KindDialogue && len([]rune(p.Text)) >= 20 && len([]rune(p.Text)) <= 160 {
						c.Sample = p.Text
						break
					}
				}
			}
		}
		// Pronouns in the narration attached to a character's own lines:
		// the tag (`"…," Lily said, folding her arms`) and a beat right
		// after that starts with one (`"Fine." She turned away.`). Other
		// sentences in the paragraph are often about someone else.
		for i, seg := range s.Segments {
			name, ok := who[seg.ID]
			if !ok {
				continue
			}
			k := charKey(name)
			var outside []string
			for _, p := range narrate.SplitQuoted(seg, "", r.normOpts(b.Slug)) {
				if p.Kind != narrate.KindDialogue {
					outside = append(outside, p.Text)
				}
			}
			t := strings.Join(outside, " ")
			if i+1 < len(s.Segments) {
				nx := s.Segments[i+1]
				if nx.Block == seg.Block && !narrate.HasQuote(nx) {
					if f := strings.Fields(nx.Text); len(f) > 0 && (heRe.MatchString(f[0]) || sheRe.MatchString(f[0])) {
						t += " " + f[0]
					}
				}
			}
			he[k] += len(heRe.FindAllString(t, -1))
			she[k] += sheCount(t)
		}
	}
	learned := r.learnedGenders(b.Slug)
	newGender := false
	for k, c := range chars {
		best, n := "", 0
		for name, cnt := range names[k] {
			if cnt > n || (cnt == n && len(name) > len(best)) {
				best, n = name, cnt
			}
		}
		c.Name = best
		switch {
		case he[k] >= 2 && he[k] >= 2*she[k]:
			c.Gender = "m"
		case she[k] >= 2 && she[k] >= 2*he[k]:
			c.Gender = "f"
		}
		// Once learned, a character's gender (so their automatic voice)
		// stays put as the window moves through the book.
		if g, ok := learned[k]; ok {
			c.Gender = g
		} else if c.Gender != "" {
			learned[k] = c.Gender
			newGender = true
		}
	}
	if newGender {
		r.saveGenders(b.Slug, learned)
	}
	r.stats.mu.Lock()
	if r.stats.m == nil {
		r.stats.m = map[string]castStatsEntry{}
	}
	r.stats.m[b.Slug] = castStatsEntry{key: key, chars: chars}
	r.stats.mu.Unlock()
	return chars
}

// ---- voices ---------------------------------------------------------------

// castPool is the voices characters are picked from: Phonon's English
// voices by gender, without the narrator's and the System's.
func (r *Renderer) castPool(gender string) []string {
	cfg := r.config()
	var pool []string
	for _, v := range readVoices(voicepack.Phonon().Dir(VoicesDir())) {
		if v.Name == cfg.Roles.Narrator || v.Name == cfg.Roles.System {
			continue
		}
		g := strings.ToLower(v.Group)
		switch {
		case strings.Contains(g, "character"):
			continue // the wizard and the dragon are for choosing, not for luck
		case gender == "f" && !strings.Contains(g, "female"):
			continue
		case gender == "m" && (strings.Contains(g, "female") || !strings.Contains(g, "male")):
			continue
		}
		pool = append(pool, v.Name)
	}
	sort.Strings(pool)
	return pool
}

// autoVoice picks a character's voice: stable for a name, matched to the
// gender guess.
func (r *Renderer) autoVoice(key, gender string) string {
	// Unsure whether it's he or she: the narrator, until someone picks a
	// voice (a wrong voice is worse than the narrator's).
	if gender == "" {
		return r.config().Roles.Narrator
	}
	pool := r.castPool(gender)
	if len(pool) == 0 {
		return r.config().Roles.Narrator
	}
	h := fnv.New32a()
	h.Write([]byte(key))
	return pool[int(h.Sum32()%uint32(len(pool)))]
}

// voiceFor maps a planned segment's speaker in chapter ch to a voice.
func (r *Renderer) voiceFor(b *library.Book, ch int, speaker string) string {
	if !strings.HasPrefix(speaker, charPrefix) {
		return r.config().Roles.voice(speaker)
	}
	key := strings.TrimPrefix(speaker, charPrefix)
	if e, ok := r.castFor(b.Slug)[key]; ok && e.Voice != "" {
		return e.Voice
	}
	gender := r.learnedGenders(b.Slug)[key]
	if gender == "" {
		if c := r.characters(b, ch)[key]; c != nil {
			gender = c.Gender
		}
	}
	return r.autoVoice(key, gender)
}

// learnedGenders are the genders learned so far for a novel's characters
// (cast-auto.json), so automatic voices don't change from chapter to
// chapter.
func (r *Renderer) learnedGenders(slug string) map[string]string {
	out := map[string]string{}
	if p, err := r.Store.FilePath(slug, "cast-auto.json"); err == nil {
		if data, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(data, &out)
		}
	}
	return out
}

func (r *Renderer) saveGenders(slug string, g map[string]string) {
	p, err := r.Store.FilePath(slug, "cast-auto.json")
	if err != nil {
		return
	}
	if data, err := json.MarshalIndent(g, "", "  "); err == nil {
		_ = os.WriteFile(p, data, 0o644)
	}
}

// castPlan applies the cast mode to a planned script: in full cast,
// attributed lines are split so the character says the quote and the
// narrator the tag; with the narrator only, System lines go to the
// narrator.
func (r *Renderer) castPlan(b *library.Book, orig *narrate.Script, pl *planned) {
	mode := r.config().Cast
	if mode == "" {
		mode = CastSystem
	}
	if mode == CastFull && r.Engine != nil && r.Engine.Name() == SystemEngineName {
		mode = CastSystem // the phone's voice has no character voices
	}
	switch mode {
	case CastNarrator:
		for i := range pl.script.Segments {
			if pl.script.Segments[i].Speaker == narrate.SpeakerSystem {
				pl.script.Segments[i].Speaker = narrate.SpeakerNarrator
			}
		}
	case CastFull:
		who := narrate.Speakers(orig)
		if len(who) == 0 {
			return
		}
		cast := r.castFor(b.Slug)
		speaker := func(name string) string {
			k := charKey(name)
			if k == "" {
				return ""
			}
			if e, ok := cast[k]; ok {
				k = e.Key // an alias
			}
			return charPrefix + k
		}
		var segs []narrate.Segment
		for _, seg := range pl.script.Segments {
			names, ok := who[seg.ID]
			if !ok {
				segs = append(segs, seg)
				continue
			}
			// Each quote its own speaker; the tags and beats the narrator's.
			segs = append(segs, narrate.SplitQuotedAs(seg, func(q int) string {
				if q < len(names) && names[q] != "" {
					return speaker(names[q])
				}
				return ""
			}, r.normOpts(b.Slug))...)
		}
		pl.script.Segments = segs
	}
}

// ---- the cast screen ------------------------------------------------------

// Cast is a novel's cast screen.
type Cast struct {
	Mode       string      `json:"mode"`
	Characters []Character `json:"characters"`
	Voices     []VoiceInfo `json:"voices"`
	Usable     bool        `json:"usable"` // full cast works now (Phonon, not the phone's voice)
}

// GetCast lists the characters who speak in a novel (most lines first) and
// the voices they can have.
func (s *Service) GetCast(slug string) (Cast, error) {
	b, err := s.Store.Load(slug)
	if err != nil {
		return Cast{}, err
	}
	s.mu.Lock()
	cfg := s.Config
	r := s.r
	s.mu.Unlock()
	if r == nil {
		r = &Renderer{Store: s.Store, Config: cfg}
	}
	out := Cast{Mode: cfg.Cast, Voices: readVoices(voicepack.Phonon().Dir(VoicesDir()))}
	if out.Mode == "" {
		out.Mode = CastSystem
	}
	out.Usable = len(out.Voices) > 0 && (r.Engine == nil || r.Engine.Name() != SystemEngineName)
	cast := r.castFor(slug)
	for _, c := range r.characters(b, s.Store.Reading(slug).Chapter) {
		ch := *c
		if e, ok := cast[c.Key]; ok {
			ch.Voice = e.Voice
		}
		if c.Gender != "" { // otherwise the narrator reads them ("Auto (narrator)")
			ch.Auto = r.autoVoice(c.Key, c.Gender)
		}
		out.Characters = append(out.Characters, ch)
	}
	sort.Slice(out.Characters, func(i, j int) bool {
		if out.Characters[i].Lines != out.Characters[j].Lines {
			return out.Characters[i].Lines > out.Characters[j].Lines
		}
		return out.Characters[i].Key < out.Characters[j].Key
	})
	if len(out.Characters) > 60 {
		out.Characters = out.Characters[:60]
	}
	if out.Characters == nil {
		out.Characters = []Character{}
	}
	if out.Voices == nil {
		out.Voices = []VoiceInfo{}
	}
	return out, nil
}

// SaveCast gives a character a voice ("" = automatic). Chapters where they
// speak render again; the rest stay as they are.
func (s *Service) SaveCast(slug, key, voice string) (Cast, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" || len(key) > 60 {
		return Cast{}, errors.New("which character?")
	}
	if voice != "" {
		ok := false
		for _, v := range readVoices(voicepack.Phonon().Dir(VoicesDir())) {
			if v.Name == voice {
				ok = true
			}
		}
		if !ok {
			return Cast{}, errors.New("no such voice: " + voice)
		}
	}
	p, err := s.Store.FilePath(slug, castFile)
	if err != nil {
		return Cast{}, err
	}
	c := loadCast(p)
	found := false
	var kept []CastEntry
	for _, e := range c.Characters {
		if e.Key == key {
			found = true
			e.Voice = voice
		}
		if e.Voice != "" || len(e.Aliases) > 0 {
			kept = append(kept, e)
		}
	}
	if !found && voice != "" {
		kept = append(kept, CastEntry{Key: key, Voice: voice})
	}
	c.Version, c.Characters = 1, kept
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return Cast{}, err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return Cast{}, err
	}
	s.mu.Lock()
	for j := range s.fresh {
		if j.slug == slug {
			delete(s.fresh, j)
		}
	}
	s.mu.Unlock()
	s.kick()
	return s.GetCast(slug)
}

// SetCastMode picks narrator only, narrator and System, or full cast.
func (s *Service) SetCastMode(mode string) {
	switch mode {
	case CastNarrator, CastFull:
	default:
		mode = CastSystem
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Config.Cast == mode || (s.Config.Cast == "" && mode == CastSystem) {
		return
	}
	s.Config.Cast = mode
	if s.r != nil {
		c := s.r.config()
		c.Cast = mode
		s.r.SetConfig(c)
	}
	s.fresh = map[job]bool{}
}

// SetSystemSound picks how the System sounds: "clean", "speaker" (band-
// limited, the default) or "room" (speaker plus a small room). Chapters
// with System lines render again.
func (s *Service) SetSystemSound(sound string) {
	p := audio.PresetSpeaker
	switch sound {
	case "clean":
		p = audio.PresetClean
	case "room":
		p = audio.PresetRoom
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Config.SystemPreset == p {
		return
	}
	s.Config.SystemPreset = p
	if s.r != nil {
		c := s.r.config()
		c.SystemPreset = p
		s.r.SetConfig(c)
	}
	s.fresh = map[job]bool{}
}

// SayAs speaks a short line in a given voice (the cast screen's preview).
func (s *Service) SayAs(text, voice string) ([]byte, error) {
	if voice == "" {
		return s.Say(text)
	}
	ok := false
	for _, v := range readVoices(voicepack.Phonon().Dir(VoicesDir())) {
		if v.Name == voice {
			ok = true
		}
	}
	if !ok {
		return nil, errors.New("no such voice: " + voice)
	}
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 300 {
		return nil, errors.New("say: text must be 1-300 characters")
	}
	return s.speakWAV("say|"+voice+"|"+text, voice, text)
}
