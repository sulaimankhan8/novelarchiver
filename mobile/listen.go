package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/service"
)

// Listen mode on Android: the same render service as the desktop, with the
// Phonon voice running inside the Go core (listenEngine, set only in builds
// made with -tags ptts for arm64; other builds offer no listening).

var errNoListen = errors.New("listening isn't available on this device")

func (c *Core) startListen(libraryDir string, emit func(string, any)) {
	if listenEngine == nil {
		return
	}
	// files/library -> files/voices
	listen.SetVoicesDir(filepath.Join(filepath.Dir(libraryDir), "voices"))
	ls := listen.NewService(c.svc.Store(), listen.Config{
		Roles:        listen.Roles{Narrator: "Miles", System: "Maeve"},
		SystemPreset: audio.PresetSpeaker,
	})
	ls.OpenEngine = listenEngine
	ls.OnPack = func(p listen.PackStatus) { emit("voicepack", p) }
	c.listen = ls
	c.applyListen(c.svc.GetSettings())
	c.reader.Listen = ls
	time.AfterFunc(30*time.Second, func() {
		ls.Maintain()
		ls.ResumeOffline() // chapters still to prepare for offline listening
	})
}

func (c *Core) applyListen(s service.Settings) {
	if c.listen == nil {
		return
	}
	ch, bytes := s.ListenLimits()
	c.listen.SetLimits(listen.Limits{Chapters: ch, Bytes: bytes})
	c.listen.SetRoles(listen.Roles{Narrator: s.ListenNarrator, System: s.ListenSystem})
	c.listen.SetPauses(listen.PauseFactor(s.ListenPauses))
	c.listen.SetEngineChoice(s.ListenEngine)
	c.listen.SetPolicy(listen.Policy{Boxes: s.ListenBoxes, Notes: s.ListenNotes, Chime: s.ListenChime})
	c.listen.SetCastMode(s.ListenCast)
	c.listen.SetSystemSound(s.ListenSound)
}

// Phones keep less listening audio by default than the desktop.
func init() {
	service.DefaultListenChapters, service.DefaultListenMB = 5, 250
	listen.DefaultPinBytes = 1 << 30
}

// nativeStatus is listen.Status plus the folder holding the chapter's
// blocks, for the Android player (ChapterPlayer.java), which plays the WAV
// files directly.
type nativeStatus struct {
	listen.Status
	Dir string `json:"dir,omitempty"`
}

// nativeChapter is what the Android player shows for a chapter (media
// notification, lock screen) and needs to move between chapters.
type nativeChapter struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Book       string `json:"book"`
	Prev       int    `json:"prev"`
	Next       int    `json:"next"`
	Listenable bool   `json:"listenable"`
	// NextListen is the next chapter that can be read aloud (auto-advance),
	// and SkipNote what to say about chapters skipped on the way.
	NextListen int    `json:"nextListen"`
	SkipNote   string `json:"skipNote,omitempty"`
	Cover      string `json:"cover,omitempty"` // file path
}

func (c *Core) listenChapter(slug string, n int) (nativeChapter, error) {
	st := c.svc.Store()
	b, err := st.Load(slug)
	if err != nil {
		return nativeChapter{}, err
	}
	idx := -1
	for i, ch := range b.Chapters {
		if ch.Number == n {
			idx = i
		}
	}
	if idx < 0 {
		return nativeChapter{}, errors.New("no such chapter")
	}
	out := nativeChapter{Number: n, Title: b.Chapters[idx].Title, Book: b.Title}
	if idx > 0 {
		out.Prev = b.Chapters[idx-1].Number
	}
	if idx < len(b.Chapters)-1 {
		out.Next = b.Chapters[idx+1].Number
	}
	var skipped []library.Chapter
	out.NextListen, skipped = listen.NextListenable(b, n)
	out.SkipNote = listen.SkipNotice(b, skipped, out.NextListen)
	_, err = st.ReadChapter(slug, n)
	out.Listenable = err == nil
	if b.Foreign() && err == nil {
		_, e := st.ReadTranslation(slug, n)
		out.Listenable = e == nil
	}
	// The heading in the text ("Chapter 3: Status Open!") beats the bare
	// title from the chapter list, as in the reader.
	if s, e := c.listen.Script(slug, n); e == nil && s.Title != "" {
		out.Title = s.Title
	}
	if b.CoverFile != "" {
		if p, e := st.FilePath(slug, b.CoverFile); e == nil {
			out.Cover = p
		}
	}
	return out, nil
}

// lastListen is where listening last stopped: the media notification's
// "resume" after the app was closed (ListenService.onPlaybackResumption).
type lastListen struct {
	Slug    string `json:"slug"`
	Chapter int    `json:"chapter"`
	Seg     int    `json:"seg"`
	nativeChapter
}

func (c *Core) lastListened() *lastListen {
	st := c.svc.Store()
	books, err := st.List()
	if err != nil {
		return nil
	}
	var best *lastListen
	var at time.Time
	for _, b := range books {
		r := st.Reading(b.Slug)
		if r.ListenedAt.IsZero() || r.Chapter == 0 || !r.ListenedAt.After(at) {
			continue
		}
		ch, err := c.listenChapter(b.Slug, r.Chapter)
		if err != nil || !ch.Listenable {
			continue
		}
		at = r.ListenedAt
		best = &lastListen{Slug: b.Slug, Chapter: r.Chapter, Seg: r.Seg, nativeChapter: ch}
	}
	return best
}

// callListen handles the listen-mode methods of Call.
func (c *Core) callListen(method string, str func(int) string, num func(int) int) (any, error, bool) {
	switch method {
	case "GetVoices", "DownloadVoices", "CancelVoiceDownload", "GetListeningAudio",
		"ClearListeningAudio", "ListenCalibrate", "GetDeviceSpeed", "GetListenEngine", "Listen.Last",
		"Listen.Prepare", "Listen.CancelPrepare", "GetPronunciations", "SavePronunciation", "GetCast", "SaveCast",
		"GetOffline", "PrepareOffline", "RemoveOffline", "ClearBookAudio",
		"Listen.Status", "Listen.Chapter", "Listen.Position", "Listen.Say", "RemoveVoices":
	default:
		return nil, nil, false
	}
	if c.listen == nil {
		return nil, errNoListen, true
	}
	switch method {
	case "Listen.Status": // [slug, chapter, posMs, rate*100]: render it (and the next) and report
		slug, n := str(0), num(1)
		c.listen.Want(slug, n)
		rate := 1.0
		if r := num(3); r > 0 {
			rate = float64(r) / 100
		}
		out := nativeStatus{Status: c.listen.StatusAt(slug, n, num(2), rate)}
		if ch := out.Chapter; ch != nil && len(ch.Blocks) > 0 {
			if p, err := c.listen.BlockPath(slug, n, ch.Blocks[0].File); err == nil {
				out.Dir = filepath.Dir(p)
			}
		}
		return out, nil, true
	case "Listen.Chapter": // [slug, chapter]
		out, err := c.listenChapter(str(0), num(1))
		if err == nil {
			_ = c.svc.Store().SetReading(str(0), num(1))
		}
		return out, err, true
	case "Listen.Say": // [text] -> a WAV file to play
		wav, err := c.listen.Say(str(0))
		if err != nil {
			return nil, err, true
		}
		p := filepath.Join(listen.VoicesDir(), "say.wav") // the app's own files
		if err := os.WriteFile(p, wav, 0o644); err != nil {
			return nil, err, true
		}
		return p, nil, true
	case "Listen.Last": // the book last listened to, for "resume" after the app was closed
		return c.lastListened(), nil, true
	case "Listen.Prepare": // [chapters ahead, timeout s]: blocks until they're rendered
		last := c.lastListened()
		if last == nil {
			return map[string]any{"ready": 0}, nil, true
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(max(60, num(1)))*time.Second)
		c.prepareMu.Lock()
		c.prepareCancel = cancel
		c.prepareMu.Unlock()
		defer cancel()
		n, err := c.listen.Prepare(ctx, last.Slug, last.Chapter, max(1, num(0)))
		if err == nil {
			c.listen.WaitOffline(ctx) // and chapters asked for offline listening
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			err = nil // stopped by Android or out of time: what's ready stays
		}
		return map[string]any{"slug": last.Slug, "chapter": last.Chapter, "ready": n}, err, true
	case "GetOffline": // [slug]
		st, err := c.listen.OfflineStatus(str(0))
		return st, err, true
	case "PrepareOffline": // [slug, chapters]
		st, err := c.listen.PrepareOffline(str(0), num(1))
		return st, err, true
	case "RemoveOffline": // [slug]
		st, err := c.listen.RemoveOffline(str(0))
		return st, err, true
	case "ClearBookAudio": // [slug]
		return c.listen.ClearBookAudio(str(0)), nil, true
	case "GetCast": // [slug]
		p, err := c.listen.GetCast(str(0))
		return p, err, true
	case "SaveCast": // [slug, character key, voice ("" = automatic)]
		p, err := c.listen.SaveCast(str(0), str(1), str(2))
		return p, err, true
	case "GetPronunciations": // [slug]
		p, err := c.listen.GetPronunciations(str(0))
		return p, err, true
	case "SavePronunciation": // [slug, term, respell]
		p, err := c.listen.SavePronunciation(str(0), str(1), str(2))
		return p, err, true
	case "Listen.CancelPrepare":
		c.prepareMu.Lock()
		if c.prepareCancel != nil {
			c.prepareCancel()
		}
		c.prepareMu.Unlock()
		return nil, nil, true
	case "GetListenEngine":
		return c.listen.Engine(), nil, true
	case "RemoveVoices":
		err := c.listen.RemoveVoices()
		return c.listen.PackStatus(), err, true
	case "Listen.Position": // [slug, chapter, seg, done 0|1]
		slug, n := str(0), num(1)
		if err := c.svc.Store().SetListenPosition(slug, n, num(2)); err != nil {
			return nil, err, true
		}
		// The audio cache keeps chapters being listened to longest and
		// lets chapters heard to the end go first.
		if num(3) == 1 {
			c.listen.Finished(slug, n)
		} else {
			c.listen.Touch(slug, n)
		}
		return nil, nil, true
	}
	switch method {
	case "GetVoices":
		return c.listen.PackStatus(), nil, true
	case "DownloadVoices":
		c.listen.DownloadPack()
		return nil, nil, true
	case "CancelVoiceDownload":
		c.listen.CancelPackDownload()
		return nil, nil, true
	case "GetListeningAudio":
		return c.listen.Usage(), nil, true
	case "ClearListeningAudio":
		return c.listen.ClearAudio(), nil, true
	case "ListenCalibrate":
		d, err := c.listen.Calibrate()
		return d, err, true
	default: // GetDeviceSpeed
		d, ok := c.listen.Speed()
		if !ok {
			return nil, nil, true
		}
		return d, nil, true
	}
}
