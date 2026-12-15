// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import "testing"

func TestRingtoneCadence(t *testing.T) {
	var r Ringtone
	buf := make([]float32, ringOn+ringOff)
	r.Render(buf)
	var on, off float64
	for i, v := range buf {
		if v > 1 || v < -1 {
			t.Fatalf("sample %d out of range: %f", i, v)
		}
		if i < ringOn {
			on += float64(v * v)
		} else {
			off += float64(v * v)
		}
	}
	if on == 0 || off != 0 {
		t.Fatalf("on %f off %f", on, off)
	}
	if buf[0] != 0 || buf[ringOn-1] > 0.01 || buf[ringOn-1] < -0.01 {
		t.Fatal("tone edges are not faded")
	}
}
