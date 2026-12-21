// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pcm

import (
	"encoding/binary"
	"testing"
)

func TestWAVHeader(t *testing.T) {
	t.Parallel()
	h := WAVHeader(48000, 10)
	if len(h) != WAVHeaderSize || string(h[0:4]) != "RIFF" || string(h[8:16]) != "WAVEfmt " || string(h[36:40]) != "data" {
		t.Fatalf("bad header % x", h)
	}
	le := binary.LittleEndian
	if le.Uint32(h[4:8]) != 56 || le.Uint32(h[24:28]) != 48000 || le.Uint32(h[28:32]) != 96000 || le.Uint32(h[40:44]) != 20 {
		t.Fatalf("bad sizes or rate in % x", h)
	}
}

func TestSampleConversion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   float32
		want int16
	}{{0, 0}, {1, 32767}, {-1, -32767}, {2, 32767}, {-3, -32767}, {0.5, 16383}} {
		if got := Int16(tc.in); got != tc.want {
			t.Errorf("Int16(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if Float32(-32768) != -1 || Float32(16384) != 0.5 {
		t.Error("Float32 does not scale by 32768")
	}
}
