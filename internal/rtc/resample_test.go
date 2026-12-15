// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"testing"
)

func TestResamplerRatio(t *testing.T) {
	r := newResampler(44100, 48000)
	in := make([]float32, 4410)
	for i := range in {
		in[i] = float32(math.Sin(2 * math.Pi * 440 * float64(i) / 44100))
	}
	out := r.process(in, nil)
	if d := len(out) - 4800; d < -2 || d > 2 {
		t.Fatalf("%d samples, want about 4800", len(out))
	}
}

func TestDownmix(t *testing.T) {
	got := downmix([]float32{1, 0, 0.5, 0.5}, 2, nil)
	if len(got) != 2 || got[0] != 0.5 || got[1] != 0.5 {
		t.Fatalf("got %v", got)
	}
}
