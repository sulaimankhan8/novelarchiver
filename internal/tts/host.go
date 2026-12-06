package tts

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sync"
	"time"
)

// HostOptions starts a voice host.
type HostOptions struct {
	Exe      string   // path to inkshelfs-voice.exe
	Args     []string // e.g. -model DIR -threads 2
	IdleExit time.Duration
	// Env adds environment variables for the host process.
	Env []string
}

// Host runs a voice engine in a child process and implements Engine.
// It starts the process on first use, restarts it once if it dies, and
// stops it after IdleExit without requests to free its memory.
type Host struct {
	opt HostOptions

	mu      sync.Mutex
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	nextID  int64
	hello   Response
	idle    *time.Timer
	started bool
}

// NewHost prepares a host; the process starts on the first call.
func NewHost(o HostOptions) *Host {
	if o.IdleExit == 0 {
		o.IdleExit = 5 * time.Minute
	}
	return &Host{opt: o}
}

func (h *Host) start() error {
	if h.cmd != nil {
		return nil
	}
	if _, err := os.Stat(h.opt.Exe); err != nil {
		return fmt.Errorf("voice program not installed: %w", err)
	}
	cmd := exec.Command(h.opt.Exe, h.opt.Args...)
	cmd.Env = append(os.Environ(), h.opt.Env...)
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	h.cmd, h.in, h.out = cmd, in, bufio.NewReaderSize(out, 1<<16)
	resp, _, err := h.roundTrip(Request{Op: "hello"})
	if err != nil {
		h.kill()
		return fmt.Errorf("voice program did not start: %w", err)
	}
	h.hello = resp
	h.started = true
	return nil
}

func (h *Host) kill() {
	if h.cmd == nil {
		return
	}
	_ = h.in.Close()
	done := make(chan struct{})
	go func() { _ = h.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = h.cmd.Process.Kill()
		<-done
	}
	h.cmd, h.in, h.out = nil, nil, nil
}

// roundTrip sends one request and reads its response (and PCM).
func (h *Host) roundTrip(req Request) (Response, []float32, error) {
	h.nextID++
	req.ID = h.nextID
	line, _ := json.Marshal(req)
	if _, err := h.in.Write(append(line, '\n')); err != nil {
		return Response{}, nil, err
	}
	raw, err := h.out.ReadBytes('\n')
	if err != nil {
		return Response{}, nil, err
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return Response{}, nil, fmt.Errorf("bad response from voice program: %w", err)
	}
	if resp.ID != req.ID {
		return Response{}, nil, errors.New("voice program answered out of order")
	}
	if !resp.OK {
		return resp, nil, errors.New(resp.Error)
	}
	var pcm []float32
	if resp.Samples > 0 {
		buf := make([]byte, 4*resp.Samples)
		if _, err := io.ReadFull(h.out, buf); err != nil {
			return Response{}, nil, err
		}
		pcm = make([]float32, resp.Samples)
		for i := range pcm {
			pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
		}
	}
	return resp, pcm, nil
}

func (h *Host) touch() {
	if h.idle != nil {
		h.idle.Stop()
	}
	h.idle = time.AfterFunc(h.opt.IdleExit, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.kill()
	})
}

func (h *Host) info() (Response, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.start(); err != nil {
		return Response{}, err
	}
	h.touch()
	return h.hello, nil
}

func (h *Host) Name() string    { r, _ := h.info(); return r.Engine }
func (h *Host) Version() string { r, _ := h.info(); return r.Version }
func (h *Host) Voices() []string {
	r, _ := h.info()
	return r.Voices
}
func (h *Host) SampleRate() int {
	r, _ := h.info()
	if r.Rate == 0 {
		return 24000
	}
	return r.Rate
}

// Speak synthesizes one utterance. If the host process died, it is
// restarted and the request retried once.
func (h *Host) Speak(ctx context.Context, voice, text string) (Audio, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return Audio{}, err
		}
		if err := h.start(); err != nil {
			return Audio{}, err
		}
		h.touch()
		resp, pcm, err := h.roundTrip(Request{Op: "speak", Voice: voice, Text: text})
		if err == nil {
			return Audio{PCM: pcm, TTFA: ms(resp.TTFAms), Took: ms(resp.TookMs)}, nil
		}
		if resp.ID != 0 && !resp.OK {
			return Audio{}, err // the engine refused the request; don't restart
		}
		h.kill() // pipe broke: restart and retry once
	}
	return Audio{}, errors.New("voice program stopped responding")
}

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

// Close stops the host process.
func (h *Host) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.idle != nil {
		h.idle.Stop()
	}
	if h.cmd != nil {
		line, _ := json.Marshal(Request{Op: "quit"})
		_, _ = h.in.Write(append(line, '\n'))
	}
	h.kill()
	return nil
}

// Serve runs the host side of the protocol over r/w for engine e. The
// voice program's main calls it with stdin/stdout.
func Serve(r io.Reader, w io.Writer, e Engine) error {
	in := bufio.NewScanner(r)
	in.Buffer(make([]byte, 1<<20), 16<<20)
	out := bufio.NewWriterSize(w, 1<<16)
	send := func(resp Response, pcm []float32) error {
		line, _ := json.Marshal(resp)
		if _, err := out.Write(append(line, '\n')); err != nil {
			return err
		}
		if len(pcm) > 0 {
			buf := make([]byte, 4*len(pcm))
			for i, x := range pcm {
				binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
			}
			if _, err := out.Write(buf); err != nil {
				return err
			}
		}
		return out.Flush()
	}
	for in.Scan() {
		var req Request
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			if err := send(Response{OK: false, Error: "bad request: " + err.Error()}, nil); err != nil {
				return err
			}
			continue
		}
		switch req.Op {
		case "hello":
			if err := send(Response{ID: req.ID, OK: true, Engine: e.Name(), Version: e.Version(),
				Rate: e.SampleRate(), Voices: e.Voices()}, nil); err != nil {
				return err
			}
		case "speak":
			a, err := e.Speak(context.Background(), req.Voice, req.Text)
			if err != nil {
				if err := send(Response{ID: req.ID, Error: err.Error()}, nil); err != nil {
					return err
				}
				continue
			}
			if err := send(Response{ID: req.ID, OK: true, Samples: len(a.PCM),
				TTFAms: float64(a.TTFA) / float64(time.Millisecond), TookMs: float64(a.Took) / float64(time.Millisecond)}, a.PCM); err != nil {
				return err
			}
		case "quit":
			return nil
		default:
			if err := send(Response{ID: req.ID, Error: "unknown op " + req.Op}, nil); err != nil {
				return err
			}
		}
	}
	return in.Err()
}

func newReader(r io.Reader) *bufio.Reader { return bufio.NewReaderSize(r, 1<<16) }
