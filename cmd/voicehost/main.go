//go:build voicehost

// Command voicehost is inkshelfs-voice.exe: the Phonon voice engine in its
// own process. InkShelfs starts it with pipes on stdin/stdout and speaks the
// protocol in internal/tts. Build it with scripts/build_voice.ps1, which compiles
// Phonon's runtime (xn-ptts, Rust) into ptts_ffi.dll first.
//
//	inkshelfs-voice.exe -model DIR [-threads 2]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/tts"
	"novelarchiver/internal/tts/ptts"
)

func main() {
	model := flag.String("model", "", "Phonon checkpoint folder (config.json, tokenizer.json, model.q8.gguf, voices/)")
	threads := flag.Int("threads", 2, "CPU threads for synthesis (1-2 is enough for one voice)")
	text := flag.String("say", "", "test: speak this to -out and exit")
	out := flag.String("out", "say.wav", "test: WAV path for -say")
	voice := flag.String("voice", "", "test: voice for -say")
	flag.Parse()
	if *model == "" {
		fmt.Fprintln(os.Stderr, "usage: inkshelfs-voice -model DIR [-threads N]")
		os.Exit(2)
	}
	e, err := ptts.Open(*model, *threads)
	if err != nil {
		fmt.Fprintln(os.Stderr, "voicehost:", err)
		os.Exit(1)
	}
	defer e.Close()
	if *text != "" {
		a, err := e.Speak(context.Background(), *voice, *text)
		if err == nil {
			err = audio.WriteWAV(*out, a.PCM, e.SampleRate())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "voicehost:", err)
			os.Exit(1)
		}
		return
	}
	if err := tts.Serve(os.Stdin, os.Stdout, e); err != nil {
		fmt.Fprintln(os.Stderr, "voicehost:", err)
		os.Exit(1)
	}
}
