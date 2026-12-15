// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import "math"

// The ringtone is two soft tones on a cycle, quiet enough not to startle.
const (
	ringRate  = 48000
	ringLowHz = 440
	ringHiHz  = 480
	ringOn    = ringRate * 2
	ringOff   = ringRate * 4
	ringFade  = ringRate / 50
	ringGain  = 0.18
)

// Ringtone renders the ringtone as 48 kHz mono for an audio output.
type Ringtone struct{ pos int }

// RingtoneRate is the sample rate Ringtone renders at.
const RingtoneRate = ringRate

// Render fills buf and returns its length; it never ends.
func (r *Ringtone) Render(buf []float32) int {
	for i := range buf {
		t := r.pos % (ringOn + ringOff)
		var v float64
		if t < ringOn {
			env := min(1, float64(t)/ringFade, float64(ringOn-t)/ringFade)
			x := float64(r.pos) / ringRate
			v = env * ringGain * (math.Sin(2*math.Pi*ringLowHz*x) + math.Sin(2*math.Pi*ringHiHz*x)) / 2
		}
		buf[i] = float32(v)
		r.pos++
	}
	return len(buf)
}
