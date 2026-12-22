// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/mediacodec/opus"
)

// Cue is a short sound for someone joining or leaving a call.
type Cue uint8

const (
	CueJoin Cue = iota + 1
	CueLeave
)

// A cue is two short notes, rising to join and falling to leave.
const (
	cueRate   = opus.SampleRate
	cueNote   = cueRate * 3 / 40
	cueLength = 2 * cueNote
	cueFade   = cueRate / 200
	cueGain   = 0.15
)

var cueNotes = [...][2]float64{
	CueJoin:  {660, 880},
	CueLeave: {880, 660},
}

// cuePlayer renders one cue as mono at cueRate.
type cuePlayer struct {
	notes [2]float64
	pos   int
}

func newCuePlayer(c Cue) *cuePlayer { return &cuePlayer{notes: cueNotes[c]} }

// mix adds the rest of the cue onto buf and reports whether the cue is over.
func (p *cuePlayer) mix(buf []float32) bool {
	for i := range buf {
		if p.pos >= cueLength {
			break
		}
		t := p.pos % cueNote
		env := min(1, float64(t)/cueFade, float64(cueNote-t)/cueFade)
		hz := p.notes[p.pos/cueNote]
		buf[i] += float32(env * cueGain * math.Sin(2*math.Pi*hz*float64(t)/cueRate))
		p.pos++
	}
	return p.pos >= cueLength
}

const (
	// cueLeaveGrace absorbs a member dropping and rejoining, as on reconnect.
	cueLeaveGrace = 2 * time.Second
	// cueOutputHold keeps a standalone cue output open past the cue's end,
	// covering the device's start-up latency.
	cueOutputHold = 500 * time.Millisecond
	// cueMaxPeers silences cues in calls with more other users than this.
	cueMaxPeers = 8
)

// memberCues decides which membership changes deserve a cue, counting users
// rather than their devices.
type memberCues struct {
	users  map[id.UserID]bool
	leftAt map[id.UserID]time.Time
}

// update takes the users now in the call and reports whether one joined. The
// first update only records who is already there.
func (m *memberCues) update(users map[id.UserID]bool, now time.Time) (joined bool) {
	prev := m.users
	m.users = users
	if prev == nil {
		return false
	}
	if m.leftAt == nil {
		m.leftAt = map[id.UserID]time.Time{}
	}
	for u := range users {
		if prev[u] {
			continue
		}
		if _, back := m.leftAt[u]; back {
			delete(m.leftAt, u)
		} else {
			joined = true
		}
	}
	for u := range prev {
		if !users[u] {
			m.leftAt[u] = now
		}
	}
	return joined && len(users) <= cueMaxPeers
}

// leaving reports whether a leave waits for its grace period.
func (m *memberCues) leaving() bool { return len(m.leftAt) > 0 }

// due settles leaves older than the grace period and reports whether any did.
func (m *memberCues) due(now time.Time) (left bool) {
	for u, at := range m.leftAt {
		if now.Sub(at) >= cueLeaveGrace {
			delete(m.leftAt, u)
			left = true
		}
	}
	return left && len(m.users) <= cueMaxPeers
}
