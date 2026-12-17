// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"maps"
	"testing"
	"time"

	"crychic/internal/state"
)

func TestStreamHealth(t *testing.T) {
	for _, tc := range []struct {
		name    string
		p       CallPeerStreamStats
		muted   bool
		settled bool
		want    state.CallReceiveHealth
	}{
		{"settling", CallPeerStreamStats{}, false, false, state.CallReceiveOK},
		{"no packets", CallPeerStreamStats{}, false, true, state.CallReceiveNoPackets},
		{"muted sender", CallPeerStreamStats{}, true, true, state.CallReceiveOK},
		{"no key", CallPeerStreamStats{PacketsReceived: 5, Encrypted: true}, false, true, state.CallReceiveNoKey},
		{"mesh has no key ring", CallPeerStreamStats{PacketsReceived: 5, Encrypted: true, ViaMesh: true}, false, true, state.CallReceiveOK},
		{"decrypt failing", CallPeerStreamStats{PacketsReceived: 5, Encrypted: true, HasKey: true, DecryptErrors: 3}, false, true, state.CallReceiveDecryptFailing},
		{"decrypting", CallPeerStreamStats{PacketsReceived: 5, Encrypted: true, HasKey: true, DecryptOK: true, DecryptErrors: 3}, false, true, state.CallReceiveOK},
	} {
		if got := streamHealth(tc.p, tc.muted, tc.settled); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestReceiveHealth(t *testing.T) {
	var h healthTracker
	t0 := time.Unix(1000, 0)
	ids := map[string]bool{"a": true, "b": true, "c": true}
	stalled, flowing := &remoteStream{}, &remoteStream{}
	streams := []streamHealthInput{
		{stalled, CallPeerStreamStats{MemberID: "b"}},
		{stalled, CallPeerStreamStats{MemberID: "c"}},
		{flowing, CallPeerStreamStats{MemberID: "c", PacketsReceived: 9}},
		{&remoteStream{}, CallPeerStreamStats{MemberID: "gone"}},
	}
	if got := h.receive(t0, ids, streams); len(got) != 0 {
		t.Fatalf("reported during grace: %v", got)
	}
	got := h.receive(t0.Add(mediaHealthGrace), ids, streams)
	want := map[string]state.CallReceiveHealth{"a": state.CallReceiveNoTrack, "b": state.CallReceiveNoPackets}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	late := &remoteStream{}
	got = h.receive(t0.Add(mediaHealthGrace+time.Second), ids, append(streams, streamHealthInput{late, CallPeerStreamStats{MemberID: "a"}}))
	if _, ok := got["a"]; ok {
		t.Fatalf("a new stream was judged before its grace: %v", got)
	}
}

func TestSendHealth(t *testing.T) {
	t0 := time.Unix(1000, 0)
	after := t0.Add(mediaHealthGrace)

	var h healthTracker
	if got := h.send(t0, false, false, 0, 0); got != state.CallSendOK {
		t.Fatal("unpublished reported during grace")
	}
	if got := h.send(after, false, false, 0, 0); got != state.CallSendNotPublished {
		t.Fatal(got)
	}

	h = healthTracker{}
	h.send(t0, true, false, 0, 0)
	h.send(t0.Add(time.Second), true, false, 50, 0)
	if got := h.send(after, true, false, 500, 0); got != state.CallSendOK {
		t.Fatal("unacknowledged send reported during grace")
	}
	if got := h.send(after.Add(time.Second), true, false, 550, 0); got != state.CallSendUnconfirmed {
		t.Fatal(got)
	}
	if got := h.send(after.Add(2*time.Second), true, false, 600, 40); got != state.CallSendOK {
		t.Fatal("a receiver report did not clear the warning")
	}

	h = healthTracker{}
	h.send(t0, true, false, 0, 0)
	h.send(t0.Add(time.Second), true, false, 50, 0)
	h.send(t0.Add(2*time.Second), true, true, 50, 0)
	if got := h.send(after.Add(time.Minute), true, false, 50, 0); got != state.CallSendOK {
		t.Fatal("muting did not reset the unacknowledged send")
	}
}
