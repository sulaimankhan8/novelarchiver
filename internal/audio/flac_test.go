package audio

import (
	"bytes"
	"math"
	"math/rand"
	"testing"
)

func TestFLACRoundTrip(t *testing.T) {
	rate := 24000
	// Speech-like: tones with an envelope, noise, silences, and a last
	// partial block.
	n := rate*3 + 1234
	pcm := make([]float32, n)
	rng := rand.New(rand.NewSource(1))
	for i := range pcm {
		tt := float64(i) / float64(rate)
		env := math.Max(0, math.Sin(2*math.Pi*1.3*tt))
		pcm[i] = float32(env * (0.3*math.Sin(2*math.Pi*180*tt) + 0.15*math.Sin(2*math.Pi*720*tt) + 0.02*rng.NormFloat64()))
	}
	for i := rate; i < rate+5000; i++ {
		pcm[i] = 0 // silence: constant subframes
	}
	var buf bytes.Buffer
	if err := EncodeFLAC(&buf, pcm, rate); err != nil {
		t.Fatal(err)
	}
	got, gotRate, err := decodeFLACInt(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if gotRate != rate || len(got) != n {
		t.Fatalf("rate %d, %d samples", gotRate, len(got))
	}
	for i, v := range pcm {
		want := int32(v * 32767)
		if got[i] != want {
			t.Fatalf("sample %d = %d, want %d", i, got[i], want)
		}
	}
	ratio := float64(buf.Len()) / float64(44+2*n)
	t.Logf("FLAC is %.0f%% of WAV", ratio*100)
	if ratio > 0.8 {
		t.Errorf("hardly compressed: %.2f", ratio)
	}
}
