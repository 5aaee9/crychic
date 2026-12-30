// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opus

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	enc, err := NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	dec, err := NewDecoder(Channels)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()

	pcm := make([]float32, FrameSize)
	var energy float64
	for frame := range 25 {
		for i := range pcm {
			pcm[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(frame*FrameSize+i)/SampleRate))
		}
		packet, err := Encode(enc, pcm)
		if err != nil || len(packet) == 0 {
			t.Fatalf("encode: %d %v", len(packet), err)
		}
		out, err := dec.Decode(packet)
		if err != nil || len(out) != FrameSize {
			t.Fatalf("decode: %d %v", len(out), err)
		}
		if frame > 5 {
			for _, s := range out {
				energy += float64(s * s)
			}
		}
	}
	if energy/float64(19*FrameSize) < 0.05 {
		t.Fatalf("decoded tone too quiet: %f", energy)
	}
	out, err := dec.DecodeLost(nil, FrameSize)
	if err != nil || len(out) != FrameSize {
		t.Fatalf("concealment: %d %v", len(out), err)
	}
}

// voice returns a second of a voiced sound followed by a second of near
// silence, over and over, and its packets.
func voice(t *testing.T, seconds int) (pcm []float32, packets [][]byte) {
	t.Helper()
	enc, err := NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	noise := rand.New(rand.NewPCG(1, 2))
	var phase float64
	for i := range seconds * SampleRate {
		phase += 2 * math.Pi * (140 + 20*math.Sin(4*math.Pi*float64(i)/SampleRate)) / SampleRate
		v := 0.0005 * noise.NormFloat64()
		if i/SampleRate%2 == 0 {
			for h := 1.0; h < 12; h++ {
				v += 0.12 / h * math.Sin(h*phase)
			}
		}
		pcm = append(pcm, float32(v))
	}
	for i := 0; i < len(pcm); i += FrameSize {
		packet, err := Encode(enc, pcm[i:i+FrameSize])
		if err != nil || len(packet) == 0 {
			t.Fatalf("encode: %d %v", len(packet), err)
		}
		packets = append(packets, append([]byte(nil), packet...))
	}
	return pcm, packets
}

func maxStep(pcm []float32) float64 {
	var step float64
	for i := 1; i < len(pcm); i++ {
		step = max(step, math.Abs(float64(pcm[i]-pcm[i-1])))
	}
	return step
}

// FFmpeg's own Opus decoder, which nsgo-media falls back to without libopus,
// clicks when a voice resumes after DTX.
func TestDecoderResumesAfterDTXWithoutClicks(t *testing.T) {
	pcm, packets := voice(t, 8)
	dec, err := NewDecoder(Channels)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	var out []float32
	dtx := 0
	for _, p := range packets {
		if len(p) <= 2 {
			dtx++
		}
		samples, err := dec.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, samples...)
	}
	if dtx == 0 {
		t.Fatal("the encoder sent no DTX packets")
	}
	if got, limit := maxStep(out), 1.5*maxStep(pcm); got > limit {
		t.Fatalf("decoded voice jumps by %.3f between samples, want at most %.3f", got, limit)
	}
}

func TestDecoderFillsLostFrame(t *testing.T) {
	pcm, packets := voice(t, 1)
	const lost = 30
	for name, next := range map[string][]byte{"FEC": packets[lost+1], "concealment": nil} {
		dec, err := NewDecoder(Channels)
		if err != nil {
			t.Fatal(err)
		}
		defer dec.Close()
		for _, p := range packets[:lost] {
			if _, err := dec.Decode(p); err != nil {
				t.Fatal(err)
			}
		}
		out, err := dec.DecodeLost(next, FrameSize)
		if err != nil {
			t.Fatal(err)
		}
		energy := func(pcm []float32) (sum float64) {
			for _, v := range pcm {
				sum += float64(v * v)
			}
			return sum
		}
		if got, want := energy(out), energy(pcm[lost*FrameSize:(lost+1)*FrameSize]); got < want/10 {
			t.Errorf("%s filled the lost frame with energy %.3f of %.3f", name, got, want)
		}
	}
}
