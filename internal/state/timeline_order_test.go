// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"testing"
	"time"
)

func TestHasOutOfOrderTimeline(t *testing.T) {
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	mk := func(seq int64, offset time.Duration) *Message {
		return &Message{
			TimelinePos: TimelinePos{Seq: seq},
			Timestamp:   base.Add(offset),
		}
	}

	tests := []struct {
		name string
		msgs []*Message
		want bool
	}{
		{
			name: "empty",
			msgs: nil,
			want: false,
		},
		{
			name: "chronological",
			msgs: []*Message{
				mk(1, 0),
				mk(2, time.Minute),
				mk(3, 2*time.Hour),
				mk(4, 3*time.Hour),
			},
			want: false,
		},
		{
			name: "minor clock skew under one hour",
			msgs: []*Message{
				mk(1, 0),
				mk(2, -10*time.Minute),
				mk(3, 5*time.Minute),
				mk(4, -5*time.Minute),
				mk(5, 10*time.Minute),
			},
			want: false,
		},
		{
			name: "single delayed message",
			msgs: []*Message{
				mk(1, 0),
				mk(2, 2*time.Hour),
				mk(3, -3*time.Hour), // 1 backward jump
				mk(4, 3*time.Hour),
			},
			want: false,
		},
		{
			name: "single netsplit burst in chronological order",
			msgs: []*Message{
				mk(1, 0),
				mk(2, 4*time.Hour),
				mk(3, 1*time.Hour), // 1 backward jump
				mk(4, 1*time.Hour+time.Minute),
				mk(5, 1*time.Hour+2*time.Minute),
				mk(6, 1*time.Hour+3*time.Minute),
				mk(7, 5*time.Hour),
			},
			want: false,
		},
		{
			name: "pending and local echoes ignored",
			msgs: []*Message{
				mk(1, 0),
				mk(2, 5*time.Hour),
				{TimelinePos: TimelinePos{}, Timestamp: base.Add(-10 * time.Hour)},
				{TimelinePos: TimelinePos{Seq: 3}, Timestamp: base.Add(-10 * time.Hour), IsPending: true},
				{TimelinePos: TimelinePos{Seq: 4}, Timestamp: base.Add(-10 * time.Hour), SendError: "failed"},
				mk(5, 6*time.Hour),
			},
			want: false,
		},
		{
			name: "repeated backward jumps",
			msgs: []*Message{
				mk(1, 10*time.Hour),
				mk(2, 1*time.Hour),  // jump 1 (-9h)
				mk(3, 12*time.Hour), // forward
				mk(4, 2*time.Hour),  // jump 2 (-10h)
			},
			want: true,
		},
		{
			name: "inversions outside 60-message tail window ignored",
			msgs: func() []*Message {
				out := []*Message{
					mk(1, 10*time.Hour),
					mk(2, 1*time.Hour),
					mk(3, 12*time.Hour),
					mk(4, 2*time.Hour),
				}
				for i := 0; i < 65; i++ {
					out = append(out, mk(int64(10+i), time.Duration(20+i)*time.Hour))
				}
				return out
			}(),
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasOutOfOrderTimeline(tc.msgs); got != tc.want {
				t.Fatalf("HasOutOfOrderTimeline() = %v, want %v", got, tc.want)
			}
		})
	}
}
