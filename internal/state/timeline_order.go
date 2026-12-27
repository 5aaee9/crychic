// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import "time"

const (
	outOfOrderWindowSize    = 60
	outOfOrderMinBackward   = time.Hour
	outOfOrderMinInversions = 2
)

// HasOutOfOrderTimeline reports whether the recent tail of msgs contains
// repeated large backward timestamp jumps (e.g. when a homeserver delivers old
// federated events out of order in live sync).
//
// It inspects at most the last 60 settled timeline messages and requires at
// least two backward jumps of an hour or more, so clock skew, a single delayed
// message, or a single netsplit burst arriving in order does not trigger it.
func HasOutOfOrderTimeline(msgs []*Message) bool {
	var (
		checked    int
		inversions int
		hasNext    bool
		nextTS     time.Time
	)
	for i := len(msgs) - 1; i >= 0 && checked < outOfOrderWindowSize; i-- {
		m := msgs[i]
		if m == nil || m.TimelinePos.IsZero() || m.Timestamp.IsZero() || m.IsPending || m.SendError != "" {
			continue
		}
		checked++
		if hasNext && m.Timestamp.Sub(nextTS) >= outOfOrderMinBackward {
			inversions++
			if inversions >= outOfOrderMinInversions {
				return true
			}
		}
		nextTS = m.Timestamp
		hasNext = true
	}
	return false
}
