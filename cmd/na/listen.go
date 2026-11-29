package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/library"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/narrate/lexicon"
	"novelarchiver/internal/tts"
)

type listenFlags struct{ voice, system, exe, model string }

func defaultPhononDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "InkShelfs", "voices", "phonon-31m-en")
}

// runListen renders saved chapters to listen-mode audio blocks with the
// real voice program, and reports how soon playback could start.
func runListen(ctx context.Context, store *library.Store, slug string, from, to int, f listenFlags) {
	if from == 0 {
		from = 1
	}
	if to == 0 {
		to = from
	}
	host := tts.NewHost(tts.HostOptions{Exe: f.exe, Args: []string{"-model", f.model, "-threads", "2"}})
	defer host.Close()
	t0 := time.Now()
	voices := host.Voices()
	if len(voices) == 0 {
		check(fmt.Errorf("voice program %s did not start (model %s)", f.exe, f.model))
	}
	fmt.Printf("voice program up in %v: %s %s, %d voices\n", time.Since(t0).Round(time.Millisecond), host.Name(), host.Version(), len(voices))
	r := &listen.Renderer{Store: store, Engine: host, Glossary: lexicon.New(lexicon.Starter()),
		Config: listen.Config{Roles: listen.Roles{Narrator: f.voice, System: f.system}, SystemPreset: audio.PresetSpeaker}}
	for n := from; n <= to; n++ {
		start := time.Now()
		ch, err := r.Render(ctx, slug, n, func(p listen.Progress) {
			fmt.Printf("  block %2d  %5.1fs audio  ready after %5.1fs  (%d sentences)\n", p.Block.Index,
				float64(p.Block.DurationMs)/1000, p.Elapsed.Seconds(), len(p.Block.Segs))
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "chapter %d: %v\n", n, err)
			continue
		}
		took := time.Since(start).Seconds()
		fmt.Printf("chapter %d: %d blocks, %.0fs of audio, rendered in %.0fs (%.1fx real time)\n  %s\n", n, len(ch.Blocks),
			float64(ch.DurationMs)/1000, took, float64(ch.DurationMs)/1000/max(took, 0.001), r.ChapterDir(slug, n))
	}
}
