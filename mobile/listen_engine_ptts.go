//go:build ptts && android && arm64

package mobile

import (
	"novelarchiver/internal/tts"
	"novelarchiver/internal/tts/ptts"
)

// listenEngine loads Phonon in-process. Four threads: on a budget phone more
// barely helps while playing, and it keeps the phone responsive and cool
// (docs/research/listen-spikes.md, S2).
var listenEngine = func(dir string) (tts.Engine, error) { return ptts.Open(dir, 4) }
