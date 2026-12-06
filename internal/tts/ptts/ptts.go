//go:build ptts

// Package ptts runs Phonon, the listen-mode voice, in-process through its
// C library (ptts_ffi, from gradium-ai/xn-ptts, MIT OR Apache-2.0). It is
// used by the Windows voice program (cmd/voicehost) and, on Android, by
// the app's Go core directly (an Android app can't start a helper program).
//
// Build with -tags ptts and the library where the cgo flags below look:
// build\voice\ on Windows (scripts/build_voice.ps1), build/android/arm64-v8a/ for
// Android (scripts/build_apk.ps1). ptts.h is the library's header, copied verbatim.
package ptts

/*
#cgo windows LDFLAGS: -L${SRCDIR}/../../../build/voice -lptts_ffi
#cgo android,arm64 LDFLAGS: -L${SRCDIR}/../../../build/android/arm64-v8a -lptts_ffi
#include <stdlib.h>
#include "ptts.h"

extern bool goFrame(float *pcm, size_t n, uintptr_t user);

static bool frameTrampoline(const float *pcm, size_t n, void *user) {
	return goFrame((float *)pcm, n, (uintptr_t)user);
}

static bool speak(PttsHandle *h, const char *text, uintptr_t user, PttsResult *out) {
	return ptts_speak(h, text, frameTrampoline, (void *)user, out);
}
*/
import "C"

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/cgo"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"novelarchiver/internal/tts"
)

// Engine is a tts.Engine over one loaded Phonon model. Phonon's calls must
// come from one thread at a time; Engine serializes them.
type Engine struct {
	mu      sync.Mutex
	h       *C.PttsHandle
	version string
	voices  []string
	current string
}

type sink struct{ pcm []float32 }

//export goFrame
func goFrame(pcm *C.float, n C.size_t, user C.uintptr_t) C.bool {
	s := cgo.Handle(user).Value().(*sink)
	s.pcm = append(s.pcm, unsafe.Slice((*float32)(unsafe.Pointer(pcm)), int(n))...)
	return C.bool(true)
}

func lastErr(h *C.PttsHandle) error {
	if p := C.ptts_last_error(h); p != nil {
		return errors.New(C.GoString(p))
	}
	return errors.New("unknown Phonon error")
}

// Open loads a Phonon checkpoint folder. threads sizes the CPU engine's
// thread pool; it only takes effect for the first Open in a process.
func Open(dir string, threads int) (*Engine, error) {
	if threads > 0 {
		os.Setenv("RAYON_NUM_THREADS", strconv.Itoa(threads))
	}
	// ptts_last_error(NULL) is per thread: load and read it on one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cd, cl := C.CString(dir), C.CString("en")
	defer C.free(unsafe.Pointer(cd))
	defer C.free(unsafe.Pointer(cl))
	h := C.ptts_new(cd, C.PTTS_UNIT_CPU, cl)
	if h == nil {
		return nil, fmt.Errorf("loading the voice: %w", lastErr(nil))
	}
	e := &Engine{h: h, version: Version(dir)}
	C.ptts_set_seed(h, 1)
	c := C.ptts_voices(h)
	for c != nil {
		s := C.GoString(c)
		if s == "" {
			break
		}
		e.voices = append(e.voices, s)
		c = (*C.char)(unsafe.Add(unsafe.Pointer(c), len(s)+1))
	}
	return e, nil
}

// Version identifies a checkpoint for cache keys: a change of model or
// config re-renders; adding voices doesn't.
func Version(dir string) string {
	h := sha256.New()
	for _, f := range []string{"config.json", "tokenizer.json"} {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			h.Write(b)
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "model.q8.gguf")); err == nil {
		fmt.Fprint(h, st.Size())
	}
	return "phonon31m-" + hex.EncodeToString(h.Sum(nil))[:12]
}

func (e *Engine) Name() string     { return "phonon" }
func (e *Engine) Version() string  { return e.version }
func (e *Engine) Voices() []string { return e.voices }
func (e *Engine) SampleRate() int  { return 24000 }

func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.h != nil {
		C.ptts_free(e.h)
		e.h = nil
	}
	return nil
}

// Speak synthesizes one utterance. The same voice and text always give the
// same audio (the seed is reset each time), so cached clips match.
func (e *Engine) Speak(ctx context.Context, voice, text string) (tts.Audio, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.h == nil {
		return tts.Audio{}, errors.New("the voice is closed")
	}
	if err := ctx.Err(); err != nil {
		return tts.Audio{}, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if voice != "" && voice != e.current {
		cv := C.CString(voice)
		ok := C.ptts_set_voice(e.h, cv)
		C.free(unsafe.Pointer(cv))
		if !ok {
			return tts.Audio{}, lastErr(e.h)
		}
		e.current = voice
	}
	C.ptts_set_seed(e.h, 1)
	s := &sink{}
	hd := cgo.NewHandle(s)
	defer hd.Delete()
	ct := C.CString(strings.TrimSpace(text))
	defer C.free(unsafe.Pointer(ct))
	var r C.PttsResult
	if !C.speak(e.h, ct, C.uintptr_t(hd), &r) {
		return tts.Audio{}, lastErr(e.h)
	}
	return tts.Audio{PCM: s.pcm, TTFA: time.Duration(float64(r.ttfa_ms) * float64(time.Millisecond)),
		Took: time.Duration(float64(r.total_ms) * float64(time.Millisecond))}, nil
}
