// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"fmt"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func TestEngineMixesCueOnce(t *testing.T) {
	e, err := newEngine(cueRate, 2, make(chan []byte, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer e.enc.Close()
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

func users(ids ...string) map[id.UserID]bool {
	m := map[id.UserID]bool{}
	for _, u := range ids {
		m[id.UserID(u)] = true
	}
	return m
}

func TestMemberCuesBaselineIsSilent(t *testing.T) {
	var m memberCues
	if m.update(users("@a:x", "@b:x"), time.Now()) {
		t.Fatal("members already in the call played a join cue")
	}
	if !m.update(users("@a:x", "@b:x", "@c:x"), time.Now()) {
		t.Fatal("a new member played no join cue")
	}
}

func TestMemberCuesAbsorbRejoin(t *testing.T) {
	var m memberCues
	now := time.Now()
	m.update(users("@a:x", "@b:x"), now)
	m.update(users("@a:x"), now)
	if m.due(now.Add(cueLeaveGrace / 2)) {
		t.Fatal("a leave played before its grace period")
	}
	if m.update(users("@a:x", "@b:x"), now.Add(time.Second)) {
		t.Fatal("rejoining within the grace period played a join cue")
	}
	if m.due(now.Add(cueLeaveGrace)) || m.leaving() {
		t.Fatal("rejoining within the grace period played a leave cue")
	}
}

func TestMemberCuesLeaveAfterGrace(t *testing.T) {
	var m memberCues
	now := time.Now()
	m.update(users("@a:x", "@b:x"), now)
	m.update(users("@a:x"), now)
	if !m.due(now.Add(cueLeaveGrace)) {
		t.Fatal("a member gone past the grace period played no leave cue")
	}
	if m.due(now.Add(2 * cueLeaveGrace)) {
		t.Fatal("a leave played twice")
	}
}

func TestMemberCuesSilentInLargeCalls(t *testing.T) {
	var many []string
	for i := range cueMaxPeers + 1 {
		many = append(many, fmt.Sprintf("@u%d:x", i))
	}
	var m memberCues
	now := time.Now()
	m.update(users(many...), now)
	if m.update(users(append(many, "@new:x")...), now) {
		t.Fatal("a join played in a call over the size limit")
	}
	m.update(users(many...), now)
	if m.due(now.Add(cueLeaveGrace)) {
		t.Fatal("a leave played in a call over the size limit")
	}
}
