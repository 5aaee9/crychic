// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"slices"
	"time"

	"crychic/internal/matrix"
	"crychic/internal/matrix/rtcwire"
)

const (
	// meshGapTimeout is how long a missing seq holds back later messages, as MSC4575 recommends.
	meshGapTimeout = 10 * time.Second
	// meshHeldMax bounds the messages held behind a gap.
	meshHeldMax = 64
)

// meshInbox puts one member's to-device messages back into seq order.
type meshInbox struct {
	next     int64
	held     map[int64]matrix.MeshSignal
	gapSince time.Time
}

// add returns the messages that are now in order, starting with sig if it is next.
func (in *meshInbox) add(sig matrix.MeshSignal, now time.Time) []matrix.MeshSignal {
	seq := sig.Msg.Seq
	// A fresh subscribe means the sender's counter for this pair started over.
	if seq == 0 && sig.Kind == rtcwire.MeshSubscribe && in.next > 0 {
		in.next, in.held, in.gapSince = 0, nil, time.Time{}
	}
	if seq < in.next {
		return nil
	}
	if in.held == nil {
		in.held = map[int64]matrix.MeshSignal{}
	}
	if _, dup := in.held[seq]; !dup {
		in.held[seq] = sig
	}
	out := in.drain()
	switch {
	case len(in.held) == 0:
		in.gapSince = time.Time{}
	case len(in.held) > meshHeldMax:
		out = append(out, in.skip(now)...)
	case len(out) > 0 || in.gapSince.IsZero():
		in.gapSince = now
	}
	return out
}

// expire skips a gap that has lasted meshGapTimeout, returning what that releases.
func (in *meshInbox) expire(now time.Time) []matrix.MeshSignal {
	if len(in.held) == 0 || now.Sub(in.gapSince) < meshGapTimeout {
		return nil
	}
	return in.skip(now)
}

// waiting reports whether messages are held behind a gap.
func (in *meshInbox) waiting() bool { return len(in.held) > 0 }

func (in *meshInbox) skip(now time.Time) []matrix.MeshSignal {
	seqs := make([]int64, 0, len(in.held))
	for seq := range in.held {
		seqs = append(seqs, seq)
	}
	in.next = slices.Min(seqs)
	out := in.drain()
	in.gapSince = time.Time{}
	if len(in.held) > 0 {
		in.gapSince = now
	}
	return out
}

func (in *meshInbox) drain() []matrix.MeshSignal {
	var out []matrix.MeshSignal
	for {
		sig, ok := in.held[in.next]
		if !ok {
			return out
		}
		delete(in.held, in.next)
		in.next++
		out = append(out, sig)
	}
}
