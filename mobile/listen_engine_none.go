//go:build !(ptts && android && arm64)

package mobile

import "novelarchiver/internal/tts"

// No Phonon in this build (emulator, 32-bit ARM, or built without -tags ptts).
var listenEngine func(dir string) (tts.Engine, error)
