// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"maps"
	"time"

	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

// mediaHealthGrace is how long a member, stream, or unacknowledged send may
// settle before it is reported; it covers SFU subscription, key delivery after
// a join or rotation, and the first receiver report.
const mediaHealthGrace = 10 * time.Second

// healthTracker remembers, across stats samples, when each thing it judges
// first appeared.
type healthTracker struct {
	since       time.Time
	memberSince map[string]time.Time
	streamSince map[*remoteStream]time.Time
	sent, acked uint64
	// unackedSince is when packets were sent with no receiver report since.
	unackedSince time.Time
}

// streamHealth judges one received stream. settled is false while the stream
// is inside its grace period.
func streamHealth(p CallPeerStreamStats, muted, settled bool) state.CallReceiveHealth {
	switch {
	case !settled:
		return state.CallReceiveOK
	case p.PacketsReceived == 0:
		if muted {
			return state.CallReceiveOK
		}
		return state.CallReceiveNoPackets
	case p.ViaMesh:
		return state.CallReceiveOK
	case p.Encrypted && !p.HasKey:
		return state.CallReceiveNoKey
	case p.Encrypted && !p.DecryptOK && p.DecryptErrors > 0:
		return state.CallReceiveDecryptFailing
	}
	return state.CallReceiveOK
}

// bestHealth keeps the stream that got furthest: a member reachable over any
// stream is fine.
func bestHealth(a, b state.CallReceiveHealth) state.CallReceiveHealth {
	if a == state.CallReceiveOK || b == state.CallReceiveOK {
		return state.CallReceiveOK
	}
	return max(a, b)
}

type streamHealthInput struct {
	stream *remoteStream
	peer   CallPeerStreamStats
}

// receive judges every member, keyed by member ID, and returns only those
// whose audio does not reach this device.
func (h *healthTracker) receive(now time.Time, memberIDs map[string]bool, streams []streamHealthInput) map[string]state.CallReceiveHealth {
	memberSince := make(map[string]time.Time, len(memberIDs))
	health := make(map[string]state.CallReceiveHealth, len(memberIDs))
	for id := range memberIDs {
		at, ok := h.memberSince[id]
		if !ok {
			at = now
		}
		memberSince[id] = at
		health[id] = state.CallReceiveOK
		if now.Sub(at) >= mediaHealthGrace {
			health[id] = state.CallReceiveNoTrack
		}
	}
	streamSince := make(map[*remoteStream]time.Time, len(streams))
	seen := map[string]bool{}
	for _, s := range streams {
		id := s.peer.MemberID
		if !memberIDs[id] {
			continue
		}
		at, ok := h.streamSince[s.stream]
		if !ok {
			at = now
		}
		streamSince[s.stream] = at
		muted := s.stream.muted != nil && s.stream.muted()
		got := streamHealth(s.peer, muted, now.Sub(at) >= mediaHealthGrace)
		if seen[id] {
			health[id] = bestHealth(health[id], got)
		} else {
			health[id], seen[id] = got, true
		}
	}
	h.memberSince, h.streamSince = memberSince, streamSince
	maps.DeleteFunc(health, func(_ string, v state.CallReceiveHealth) bool { return v == state.CallReceiveOK })
	return health
}

// send judges this device's own audio from the packets it sent and the
// packets receivers acknowledged in their reports. silent is true while the
// microphone is muted or push-to-talk is idle.
func (h *healthTracker) send(now time.Time, published, silent bool, sent, acked uint64) state.CallSendHealth {
	if h.since.IsZero() {
		h.since = now
	}
	if silent {
		h.sent, h.acked, h.unackedSince = sent, acked, time.Time{}
		return state.CallSendOK
	}
	if !published {
		h.sent, h.acked, h.unackedSince = 0, 0, time.Time{}
		if now.Sub(h.since) < mediaHealthGrace {
			return state.CallSendOK
		}
		return state.CallSendNotPublished
	}
	switch {
	case acked > h.acked || sent < h.sent:
		h.unackedSince = time.Time{}
	case sent > h.sent && h.unackedSince.IsZero():
		h.unackedSince = now
	}
	h.sent, h.acked = sent, acked
	if !h.unackedSince.IsZero() && now.Sub(h.unackedSince) >= mediaHealthGrace {
		return state.CallSendUnconfirmed
	}
	return state.CallSendOK
}

// recordHealth publishes the media health of a stats sample to the call state.
func (k *call) recordHealth(now time.Time, members map[string]calls.CallMember, streams []streamHealthInput, published bool, sent, acked uint64) {
	h := &k.stats.health
	ids := make(map[string]bool, len(members))
	for _, m := range members {
		ids[m.MemberID] = true
	}
	receive := h.receive(now, ids, streams)
	cur := k.ctl.State()
	send := h.send(now, published, cur.Muted || (cur.PushToTalk && !cur.Talking), sent, acked)
	if maps.Equal(receive, cur.ReceiveHealth) && send == cur.SendHealth {
		return
	}
	k.ctl.update(func(st *state.ActiveCall) {
		st.ReceiveHealth, st.SendHealth = receive, send
	})
}
