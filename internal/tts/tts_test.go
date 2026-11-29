package tts

import (
	"context"
	"io"
	"testing"
)

// TestProtocol runs Serve and the client's wire format over in-memory pipes.
func TestProtocol(t *testing.T) {
	appToHostR, appToHostW := io.Pipe()
	hostToAppR, hostToAppW := io.Pipe()
	go func() { _ = Serve(appToHostR, hostToAppW, Tone{}); hostToAppW.Close() }()
	h := &Host{}
	h.in, h.out = appToHostW, newReader(hostToAppR)
	h.cmd = nil
	resp, _, err := h.roundTrip(Request{Op: "hello"})
	if err != nil || resp.Engine != "tone" || len(resp.Voices) != 2 || resp.Rate != 24000 {
		t.Fatalf("hello = %+v, %v", resp, err)
	}
	resp, pcm, err := h.roundTrip(Request{Op: "speak", Voice: "A", Text: "Fifteen chars!!"})
	if err != nil || len(pcm) != resp.Samples || len(pcm) != 24000+4800 {
		t.Fatalf("speak: %d samples (%+v), %v", len(pcm), resp, err)
	}
	if pcm[2400+100] == 0 {
		t.Error("tone missing")
	}
	if _, _, err := h.roundTrip(Request{Op: "nope"}); err == nil {
		t.Error("unknown op should fail")
	}
	// A second speak after an error still lines up.
	if _, pcm, err := h.roundTrip(Request{Op: "speak", Voice: "B", Text: "Hi."}); err != nil || len(pcm) == 0 {
		t.Fatalf("speak after error: %v", err)
	}
	_ = context.Background()
}
