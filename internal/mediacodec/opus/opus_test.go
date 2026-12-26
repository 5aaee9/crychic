// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opus

import (
	"math"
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
