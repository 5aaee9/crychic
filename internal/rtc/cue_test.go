// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import "testing"

func TestEngineMixesCueOnce(t *testing.T) {
	e, err := newEngine(cueRate, 2, make(chan []byte, 1))
	if err != nil {
		t.Fatal(err)
	}
	e.playCue(CueJoin)
	buf := make([]float32, 2*(cueLength+cueRate/10))
	e.onRender(buf)
	var energy float64
	for i, v := range buf {
		if v > 1 || v < -1 {
			t.Fatalf("sample %d out of range: %f", i, v)
		}
		if i >= 2*cueLength && v != 0 {
			t.Fatalf("sample %d after the cue is %f", i, v)
		}
		energy += float64(v * v)
	}
	if energy == 0 {
		t.Fatal("cue is silent")
	}
	if e.cue.Load() != nil {
		t.Fatal("finished cue is still queued")
	}
}

func TestCueNotesFade(t *testing.T) {
	buf := make([]float32, cueLength)
	newCuePlayer(CueLeave).mix(buf)
	for _, i := range []int{0, cueNote - 1, cueNote, cueLength - 1} {
		if buf[i] > 0.01 || buf[i] < -0.01 {
			t.Fatalf("note edge %d is not faded: %f", i, buf[i])
		}
	}
}
