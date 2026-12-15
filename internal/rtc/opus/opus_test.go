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
	dec, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}

	pcm := make([]float32, FrameSize)
	out := make([]float32, FrameSize)
	packet := make([]byte, MaxPacket)
	var energy float64
	for frame := range 25 {
		for i := range pcm {
			pcm[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(frame*FrameSize+i)/SampleRate))
		}
		n, err := enc.Encode(pcm, packet)
		if err != nil || n == 0 {
			t.Fatalf("encode: %d %v", n, err)
		}
		got, err := dec.Decode(packet[:n], out)
		if err != nil || got != FrameSize {
			t.Fatalf("decode: %d %v", got, err)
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
	if got, err := dec.Decode(nil, out); err != nil || got != FrameSize {
		t.Fatalf("concealment: %d %v", got, err)
	}
}
