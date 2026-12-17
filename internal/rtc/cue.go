// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"

	"crychic/internal/rtc/opus"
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
