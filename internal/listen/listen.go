// Package listen renders chapters to audio for listen mode.
//
// A chapter becomes a series of block files (audio/<ch>/block_NNN.wav) plus
// blocks.json, which says where every sentence starts and ends inside each
// block, so the reader can highlight the sentence being spoken and start
// playback from any sentence. Blocks ramp up in length — the first holds just
// the opening clause, then about 8 s, 20 s and 45 s — so playback starts
// within a second or two while the rest renders ahead.
//
// Every synthesized clip is cached by (engine, model version, voice, text).
// Changing a pause, the System preset or a voice's gain only re-mixes blocks;
// re-scraping a chapter re-synthesizes only the sentences whose text changed.
package listen

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/narrate/lexicon"
	"novelarchiver/internal/narrate/normalize"
	"novelarchiver/internal/tts"
)

// Version changes whenever the block layout or mixing changes in a way that
// makes old blocks wrong.
const Version = 1

// Roles maps the script's speakers to engine voices.
type Roles struct {
	Narrator string `json:"narrator"`
	System   string `json:"system"`
	Note     string `json:"note,omitempty"` // empty: the narrator reads notes
}

func (r Roles) voice(speaker string) string {
	switch speaker {
	case narrate.SpeakerSystem:
		if r.System != "" {
			return r.System
		}
	case narrate.SpeakerNote:
		if r.Note != "" {
			return r.Note
		}
	}
	return r.Narrator
}

// DefaultPauses is the starting pause ladder in milliseconds (see the
// research report); the listener's pause-length setting scales it.
var DefaultPauses = map[narrate.Pause]int{
	narrate.PauseClause: 220, narrate.PauseSentence: 480, narrate.PauseSpeaker: 520,
	narrate.PauseLine: 420, narrate.PauseParagraph: 900, narrate.PauseSystem: 480,
	narrate.PauseBeat: 1000, narrate.PauseTitle: 1500, narrate.PauseScene: 1800, narrate.PauseEnd: 2500,
}

// Config shapes how chapters sound.
type Config struct {
	Roles        Roles
	SystemPreset audio.Preset
	// GainDB is each voice's calibration offset (voice name -> dB), so all
	// voices sit at the same loudness.
	GainDB      map[string]float64
	PauseFactor float64 // 1 = default pauses
	JitterPct   float64 // pause variation; default 12
	// Policy is what of a chapter is read aloud (policy.go).
	Policy Policy `json:"policy,omitempty"`
	// Cast is narrator only, narrator and System, or full cast (cast.go).
	Cast string `json:"cast,omitempty"`
}

// Renderer turns chapters into blocks.
type Renderer struct {
	Store    *library.Store
	Engine   tts.Engine
	Glossary *lexicon.Glossary
	Config   Config
	// OnSpeak, if set, is told how long each synthesized clip took (the
	// Service measures the device's speed from it).
	OnSpeak func(took time.Duration, audioSec float64)

	mu sync.Mutex // one render at a time per renderer (the engine is serial)

	// filesMu keeps a repair of a finished chapter's files and a new render
	// of it apart.
	filesMu    sync.Mutex
	unrepaired map[string]bool // chapters that couldn't be repaired

	cfgMu sync.Mutex // Config may change (Settings) while a render runs

	liveMu    sync.Mutex
	live      *Chapter // a copy of the chapter being rendered, for status polls
	liveID    string
	liveSpeed float64 // seconds of audio made per second, lately (0: not known yet)
	liveEstMs int     // the whole chapter's length, estimated from its text

	earlier earlierCache // scripts of earlier chapters (status sheets, notes)
	stats   castStats    // who speaks in each novel (cast.go)
	glossMu sync.Mutex
	gloss   map[string]glossCache // per-novel pronunciations
}

// Live returns the blocks written so far for the chapter being rendered,
// without touching blocks.json (which a poll must not hold open on Windows
// while the renderer replaces it).
func (r *Renderer) Live(slug string, ch int) *Chapter {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	if r.live == nil || r.liveID != fmt.Sprint(slug, "/", ch) {
		return nil
	}
	c := *r.live
	c.Blocks = append([]Block(nil), r.live.Blocks...)
	return &c
}

// LiveStats is how fast the chapter being rendered is being made (seconds
// of audio per second; 0 when not known yet) and how long it will be in
// all (estimated; 0 when not known).
func (r *Renderer) LiveStats(slug string, ch int) (speed float64, estMs int) {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	if r.live == nil || r.liveID != fmt.Sprint(slug, "/", ch) {
		return 0, 0
	}
	return r.liveSpeed, r.liveEstMs
}

func (r *Renderer) setStats(speed float64, estMs int) {
	r.liveMu.Lock()
	r.liveSpeed, r.liveEstMs = speed, estMs
	r.liveMu.Unlock()
}

func (r *Renderer) setLive(slug string, ch int, c *Chapter) {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	if c == nil {
		r.live, r.liveID, r.liveSpeed, r.liveEstMs = nil, "", 0, 0
		return
	}
	cp := *c
	cp.Blocks = append([]Block(nil), c.Blocks...)
	r.live, r.liveID = &cp, fmt.Sprint(slug, "/", ch)
}

// SegTime places a sentence inside a block, in milliseconds from the start
// of that block. A sentence split over two blocks appears in both.
type SegTime struct {
	ID    int `json:"id"`
	Start int `json:"start"`
	End   int `json:"end"`
	// Est: Start is an estimate (a short sentence spoken in one clip with
	// the one before it). The others are exact, just after a pause, so
	// skips land on them and never in the middle of a word.
	Est bool `json:"est,omitempty"`
}

// Block is one audio file of a chapter.
type Block struct {
	Index      int       `json:"index"`
	File       string    `json:"file"`    // name inside the chapter folder
	StartMs    int       `json:"startMs"` // offset from the chapter start
	DurationMs int       `json:"durationMs"`
	Segs       []SegTime `json:"segs"`
}

// Chapter is blocks.json.
type Chapter struct {
	Version    int     `json:"version"`
	Key        string  `json:"key"` // changes when anything that affects the audio changes
	Chapter    int     `json:"chapter"`
	Title      string  `json:"title"`
	Blocks     []Block `json:"blocks"`
	DurationMs int     `json:"durationMs"`
	Complete   bool    `json:"complete"`
	Segments   int     `json:"segments"`
	// Audio is how the block files are written (audioFormat). Older ones
	// are repaired when the chapter is next listened to (Renderer.repair).
	Audio int `json:"audio,omitempty"`
}

// audioFormat 2: every FLAC frame says its sample rate, and files have a
// seek table. Android can't seek in older files: no sound until the next
// block.
const audioFormat = 2

// Progress reports one finished block and how long the chapter has taken.
type Progress struct {
	Block   Block
	Elapsed time.Duration
}

// ErrNoText means the chapter has no saved English text to narrate.
var ErrNoText = errors.New("this chapter has no saved English text to narrate")

// ChapterDir is where a chapter's blocks live.
func (r *Renderer) ChapterDir(slug string, ch int) string { return chapterDir(r.Store, slug, ch) }

func chapterDir(st *library.Store, slug string, ch int) string {
	return filepath.Join(st.AudioDir(slug), fmt.Sprintf("%04d", ch))
}

// clipPath keeps a chapter's clips inside its own folder, so deleting the
// folder frees everything the chapter used (see Cache). Clips only live
// while the chapter renders: they let a cancelled render resume cheaply.
func (r *Renderer) clipPath(slug string, ch int, key string) string {
	return filepath.Join(r.ChapterDir(slug, ch), "clips", key+".pcm")
}

// Script builds the narration script for a saved chapter.
func (r *Renderer) Script(b *library.Book, ch int) (*narrate.Script, error) {
	var body string
	var err error
	if b.Foreign() {
		body, err = r.Store.ReadTranslation(b.Slug, ch)
	} else {
		body, err = r.Store.ReadChapter(b.Slug, ch)
	}
	if err != nil {
		return nil, ErrNoText
	}
	title := ""
	for _, c := range b.Chapters {
		if c.Number == ch {
			title = c.Title
		}
	}
	s, err := narrate.Build(body, narrate.Options{Chapter: ch, Title: title, Normalize: r.normOpts(b.Slug)})
	if err != nil {
		return nil, err
	}
	s.SourceHash = narrate.HashSource(body)
	return s, nil
}

// normOpts is how chapter text is cleaned for the voice: the same for a
// whole chapter and for the quotes cut from it in full cast. A word the
// novel has a pronunciation for is never spelled out: shouted, "KAI" is
// still Kai.
func (r *Renderer) normOpts(slug string) normalize.Options {
	g := r.glossaryFor(slug)
	if g == nil {
		return normalize.Options{}
	}
	return normalize.Options{Known: func(w string) bool {
		_, ok := g.Lookup(w)
		return ok
	}}
}

// Load returns a chapter's blocks.json, if one has been written.
func (r *Renderer) Load(slug string, ch int) (*Chapter, error) {
	data, err := os.ReadFile(filepath.Join(r.ChapterDir(slug, ch), "blocks.json"))
	if err != nil {
		return nil, err
	}
	var c Chapter
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// repair brings a finished chapter's older audio files up to audioFormat,
// without making or changing any sound, and returns its blocks.json (nil
// if there was nothing to do or it failed).
func (r *Renderer) repair(slug string, ch int) *Chapter {
	r.filesMu.Lock()
	defer r.filesMu.Unlock()
	id := fmt.Sprint(slug, "/", ch)
	c, err := r.Load(slug, ch)
	if err != nil || !c.Complete || c.Audio >= audioFormat || r.unrepaired[id] {
		return nil
	}
	dir := r.ChapterDir(slug, ch)
	for _, bl := range c.Blocks {
		if !strings.HasSuffix(bl.File, ".flac") {
			continue // WAV, from before FLAC
		}
		if err = repairFile(filepath.Join(dir, bl.File)); err != nil {
			break
		}
	}
	if err == nil {
		c.Audio = audioFormat
		err = writeJSON(filepath.Join(dir, "blocks.json"), c)
	}
	if err != nil { // it still plays; try again next time the app starts
		if r.unrepaired == nil {
			r.unrepaired = map[string]bool{}
		}
		r.unrepaired[id] = true
		return nil
	}
	return c
}

func repairFile(path string) error {
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data, err := audio.RepairFLAC(old)
	if err != nil || len(data) == len(old) {
		return err
	}
	// Never leave half a file behind.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// key identifies what a chapter's audio is made from: the planned script
// (what is read, after the content policy) as the voice will say it, the
// engine and the sound settings. A pronunciation edit changes the key only
// of chapters that contain the term.
func (r *Renderer) key(b *library.Book, pl planned) string {
	h := sha256.New()
	cfg := r.config()
	gains := cfg.GainDB
	// The policy, the cast and the gains show in the segments below, as
	// each one's voice and level: a chapter's key changes only when what
	// it says, or who says it, changes.
	preset := cfg.SystemPreset
	cfg.Policy, cfg.Cast, cfg.GainDB, cfg.Roles, cfg.SystemPreset = Policy{}, "", nil, Roles{}, ""

	cj, _ := json.Marshal(cfg)
	s := pl.script
	fmt.Fprintf(h, "v%d|n%d|%s|%s|%s|%s|", Version, narrate.Version, s.SourceHash, r.Engine.Name(), r.Engine.Version(), cj)
	g := r.glossaryFor(b.Slug)
	for _, seg := range s.Segments {
		spoken := seg.Spoken
		if g != nil {
			spoken = g.Respell(spoken)
		}
		voice := r.voiceFor(b, s.Chapter, seg.Speaker)
		sound := ""
		if seg.Speaker == narrate.SpeakerSystem {
			sound = string(preset) // only System lines carry the System sound
		}
		fmt.Fprintf(h, "%d|%s|%s|%s|%.1f|%s|%s\x00", seg.ID, seg.Pause, seg.Speaker, voice, gains[voice], sound, spoken)
		if pl.chimes[seg.ID] {
			h.Write([]byte("chime\x00"))
		}
	}
	fmt.Fprintf(h, "end|%v|%s", pl.chimes[-1], r.config().Policy.withDefaults().Chime)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func (r *Renderer) config() Config {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	return r.Config
}

// SetConfig changes how chapters sound from the next render on. Chapters
// rendered with other settings are no longer fresh and render again.
func (r *Renderer) SetConfig(c Config) {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	r.Config = c
}

// Fresh reports whether a chapter's blocks are complete and were made from
// its current text with the current settings.
func (r *Renderer) Fresh(slug string, ch int) bool {
	c, err := r.Load(slug, ch)
	if err != nil || !c.Complete {
		return false
	}
	b, err := r.Store.Load(slug)
	if err != nil {
		return false
	}
	s, err := r.Script(b, ch)
	if err != nil {
		return false
	}
	return c.Key == r.key(b, r.plan(b, s, r.config().Policy))
}

// blockTargetMs is how long block i should be: short first blocks so
// playback starts at once, then steady ones.
func blockTargetMs(i int) int {
	// A block plays only once it's whole, so on a device that only just
	// keeps up, the player has to wait for a whole block's worth of work
	// ahead: blocks stay at about 15 s (they were 45 s, which on a phone
	// meant stopping every block). Phonon on a PC renders about 3x faster
	// than real time, so the short start keeps ahead from the first second.
	switch i {
	case 0:
		return 0 // just the first unit
	case 1:
		return 3000
	case 2:
		return 8000
	}
	return steadyBlockMs
}

const steadyBlockMs = 15000

// blockOverMs is how far blocks run past their target: they end with a
// whole clip (on a phone, 8 s blocks came out at 15 s and 15 s ones at 17).
const blockOverMs = 6000

// Render renders chapter ch of a book (skipping work already cached) and
// calls onBlock as each block is written, so playback can start before the
// chapter is done.
func (r *Renderer) Render(ctx context.Context, slug string, ch int, onBlock func(Progress)) (*Chapter, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := time.Now()
	b, err := r.Store.Load(slug)
	if err != nil {
		return nil, err
	}
	s, err := r.Script(b, ch)
	if err != nil {
		return nil, err
	}
	cfg := r.config()
	pl := r.plan(b, s, cfg.Policy)
	// Every voice in the chapter at the same level, measured before the key
	// (which includes each voice's level).
	used := map[string]bool{}
	var voices []string
	for _, seg := range pl.script.Segments {
		if v := r.voiceFor(b, ch, seg.Speaker); !used[v] {
			used[v] = true
			voices = append(voices, v)
		}
	}
	r.ensureGains(voices)
	cfg = r.config()
	key := r.key(b, pl)
	gloss := r.glossaryFor(slug)
	dir := r.ChapterDir(slug, ch)
	if old, err := r.Load(slug, ch); err == nil && old.Key == key && old.Complete {
		if onBlock != nil {
			for _, bl := range old.Blocks {
				onBlock(Progress{Block: bl, Elapsed: time.Since(start)})
			}
		}
		return old, nil
	}
	// Blocks in the folder are from an older render; clips are kept, since
	// a cancelled render of the same text can reuse them.
	r.filesMu.Lock()
	clearBlocks(dir)
	r.filesMu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	rate := r.Engine.SampleRate()
	out := &Chapter{Version: Version, Key: key, Chapter: ch, Title: s.Title, Segments: len(pl.script.Segments), Audio: audioFormat}
	r.setLive(slug, ch, out)
	defer r.setLive(slug, ch, nil)
	units := withChimes(narrate.Units(pl.script, 0, narrate.DefaultChunk), pl.chimes, cfg.Policy.withDefaults().Chime)

	// How fast the chapter is really made (synthesis, mixing, saving, and
	// the extra voices of full cast), over the last few blocks that needed
	// the voice; and how long it will be, from how much of its text is done.
	totalChars, doneChars := 0, 0
	for _, u := range units {
		totalChars += len([]rune(u.Text))
	}
	type took struct {
		wall  time.Duration
		audio int
	}
	var recent []took
	blockStart, blockSynth := time.Now(), false

	var pending []narrate.Unit
	var parts []audio.Part
	pendingMs := 0
	flush := func() error {
		if len(parts) == 0 {
			return nil
		}
		bl, err := r.writeBlock(dir, out, pending, parts, rate)
		if err != nil {
			return err
		}
		if blockSynth { // blocks of saved clips say nothing about speed
			recent = append(recent, took{time.Since(blockStart), bl.DurationMs})
			if len(recent) > 4 {
				recent = recent[1:]
			}
		}
		speed := 0.0
		var wall time.Duration
		ms := 0
		for _, t := range recent {
			wall += t.wall
			ms += t.audio
		}
		if wall > 0 && ms >= 4000 {
			speed = float64(ms) / 1000 / wall.Seconds()
		}
		est := 0
		if doneChars > 0 && totalChars > 0 {
			est = out.DurationMs * totalChars / doneChars
		}
		r.setStats(speed, est)
		blockStart, blockSynth = time.Now(), false
		if err := writeJSON(filepath.Join(dir, "blocks.json"), out); err != nil {
			return err
		}
		r.setLive(slug, ch, out)
		if onBlock != nil {
			onBlock(Progress{Block: bl, Elapsed: time.Since(start)})
		}
		pending, parts, pendingMs = nil, nil, 0
		return nil
	}
	for _, u := range units {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		voice := r.voiceFor(b, ch, u.Speaker)
		var pcm []float32
		preset := audio.PresetClean
		if u.Speaker == SpeakerChime {
			pcm = Chime(u.Text, rate) // a box passed over
			voice = ""
		} else {
			text := u.Text
			if gloss != nil {
				text = gloss.Respell(text)
			}
			var err error
			var made bool
			pcm, made, err = r.clip(ctx, slug, ch, voice, text)
			if err != nil {
				return out, fmt.Errorf("speaking %q: %w", clipText(text), err)
			}
			blockSynth = blockSynth || made
			if u.Speaker == narrate.SpeakerSystem {
				preset = cfg.SystemPreset
			}
		}
		pause := DefaultPauses[u.Pause] // the mixer scales it by PauseFactor
		doneChars += len([]rune(u.Text))
		pending = append(pending, u)
		parts = append(parts, audio.Part{PCM: pcm, GainDB: cfg.GainDB[voice], Preset: preset, PauseMs: pause})
		pendingMs += len(pcm)*1000/rate + pause
		if pendingMs >= blockTargetMs(len(out.Blocks)) {
			if err := flush(); err != nil {
				return out, err
			}
		}
	}
	if err := flush(); err != nil {
		return out, err
	}
	out.Complete = true
	if err := writeJSON(filepath.Join(dir, "blocks.json"), out); err != nil {
		return out, err
	}
	// The blocks hold everything the player needs: drop the clips, which
	// are as big again (a settings change re-synthesizes instead).
	_ = os.RemoveAll(filepath.Join(dir, "clips"))
	return out, nil
}

// clearBlocks removes a chapter's blocks and blocks.json, keeping clips.
func clearBlocks(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if n := e.Name(); n == "blocks.json" || (strings.HasPrefix(n, "block_") && (strings.HasSuffix(n, ".wav") || strings.HasSuffix(n, ".flac"))) {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

// clip synthesizes one unit (made: true), or loads it from the clip cache.
func (r *Renderer) clip(ctx context.Context, slug string, ch int, voice, text string) (pcm []float32, made bool, err error) {
	h := sha256.Sum256([]byte(r.Engine.Name() + "\x00" + r.Engine.Version() + "\x00" + voice + "\x00" + text))
	key := hex.EncodeToString(h[:10])
	p := r.clipPath(slug, ch, key)
	if pcm, err := audio.ReadRaw16(p); err == nil && len(pcm) > 0 {
		return pcm, false, nil
	}
	t0 := time.Now()
	a, err := r.Engine.Speak(ctx, voice, text)
	if err != nil {
		return nil, false, err
	}
	if r.OnSpeak != nil && r.Engine.SampleRate() > 0 {
		r.OnSpeak(time.Since(t0), float64(len(a.PCM))/float64(r.Engine.SampleRate()))
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
		_ = audio.WriteRaw16(p, a.PCM)
	}
	return a.PCM, true, nil
}

func (r *Renderer) writeBlock(dir string, out *Chapter, units []narrate.Unit, parts []audio.Part, rate int) (Block, error) {
	idx := len(out.Blocks)
	sum := sha256.Sum256([]byte(fmt.Sprint(out.Key, "/", idx)))
	seed := int64(binary.LittleEndian.Uint64(sum[:8]))
	cfg := r.config()
	m := audio.Mix(parts, audio.MixOptions{Rate: rate, Seed: seed, JitterPct: jitter(cfg),
		PauseFactor: cfg.PauseFactor})
	bl := Block{Index: idx, File: fmt.Sprintf("block_%03d.flac", idx), StartMs: out.DurationMs,
		DurationMs: len(m.PCM) * 1000 / rate}
	toMs := func(samples int) int { return samples * 1000 / rate }
	for i, u := range units {
		start, end := m.Starts[i], m.Ends[i]
		total := 0
		for _, w := range u.Weights {
			total += w
		}
		pos := start
		for j, id := range u.Segs {
			segEnd := end
			if j < len(u.Segs)-1 && total > 0 {
				segEnd = pos + (end-start)*u.Weights[j]/total
			}
			bl.Segs = append(bl.Segs, SegTime{ID: id, Start: toMs(pos), End: toMs(segEnd), Est: j > 0})
			pos = segEnd
		}
	}
	// Lossless FLAC: about half the size of WAV for speech (audio/flac.go).
	if err := audio.WriteFLAC(filepath.Join(dir, bl.File), m.PCM, rate); err != nil {
		return Block{}, err
	}
	out.Blocks = append(out.Blocks, bl)
	out.DurationMs += bl.DurationMs
	return bl, nil
}

func jitter(c Config) float64 {
	if c.JitterPct == 0 {
		return 12
	}
	return c.JitterPct
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	// On Windows a rename over a file someone is reading fails for that
	// moment ("Access is denied"); readers are quick, so retry briefly.
	for i := 0; ; i++ {
		err = os.Rename(tmp, path)
		if err == nil || i == 50 {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func clipText(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
