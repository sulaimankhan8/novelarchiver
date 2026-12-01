//go:build !android

package mobile

import "novelarchiver/internal/tts"

// SilentVoice turns listening on for cmd/androidsim, which has no voice to
// run. Call it before New. It isn't in the phone app.
func SilentVoice() {
	listenEngine = func(string) (tts.Engine, error) { return tts.Tone{}, nil }
}
