// Package tts is the boundary between listen mode and voice engines.
//
// On Windows the engine (Phonon, via its native ptts_ffi.dll) runs in a
// separate program, inkshelfs-voice.exe, that is downloaded with the voice
// pack. InkShelfs.exe therefore stays a single self-contained file, the
// engine's memory can be released when nobody is listening, and a native
// crash can't take the app down. The two talk over the child's stdin and
// stdout, so the app still opens no network ports.
//
// Wire protocol, one request at a time:
//
//	app  -> host: one JSON Request per line
//	host -> app:  one JSON Response line, then Response.Samples float32
//	              little-endian PCM samples (24 kHz mono) when OK
package tts

import (
	"context"
	"time"
)

// Engine speaks text.
type Engine interface {
	// Name and Version identify the engine and model, for cache keys.
	Name() string
	Version() string
	Voices() []string
	SampleRate() int
	Speak(ctx context.Context, voice, text string) (Audio, error)
	Close() error
}

// Audio is one synthesized utterance.
type Audio struct {
	PCM  []float32
	TTFA time.Duration // time to first audio inside the engine
	Took time.Duration
}

// Request is a host command.
type Request struct {
	Op    string `json:"op"` // "hello", "speak", "quit"
	ID    int64  `json:"id"`
	Voice string `json:"voice,omitempty"`
	Text  string `json:"text,omitempty"`
}

// Response answers a Request.
type Response struct {
	ID      int64    `json:"id"`
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Samples int      `json:"samples,omitempty"`
	TTFAms  float64  `json:"ttfaMs,omitempty"`
	TookMs  float64  `json:"tookMs,omitempty"`
	Engine  string   `json:"engine,omitempty"`  // hello
	Version string   `json:"version,omitempty"` // hello
	Rate    int      `json:"rate,omitempty"`    // hello
	Voices  []string `json:"voices,omitempty"`  // hello
}
