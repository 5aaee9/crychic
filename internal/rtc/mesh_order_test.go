// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"testing"
	"time"

	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/rtcwire"
)

func seqSignal(kind rtcwire.MeshKind, seq int64) calls.MeshSignal {
	return calls.MeshSignal{Kind: kind, Msg: rtcwire.MeshMessage{Seq: seq}}
}

func seqs(sigs []calls.MeshSignal) []int64 {
	var out []int64
	for _, s := range sigs {
		out = append(out, s.Msg.Seq)
	}
	return out
}

func TestMeshInboxOrders(t *testing.T) {
	var in meshInbox
	now := time.Now()
	if got := in.add(seqSignal(rtcwire.MeshCandidates, 2), now); len(got) != 0 {
		t.Fatalf("released %v ahead of seq 0", seqs(got))
	}
	if got := in.add(seqSignal(rtcwire.MeshDescription, 1), now); len(got) != 0 {
		t.Fatalf("released %v ahead of seq 0", seqs(got))
	}
	got := in.add(seqSignal(rtcwire.MeshSubscribe, 0), now)
	if want := []int64{0, 1, 2}; !equalSeqs(seqs(got), want) {
		t.Fatalf("got %v, want %v", seqs(got), want)
	}
	if in.waiting() {
		t.Fatal("still waiting")
	}
	if got := in.add(seqSignal(rtcwire.MeshCandidates, 1), now); len(got) != 0 {
		t.Fatal("released a duplicate")
	}
}

func TestMeshInboxSkipsGap(t *testing.T) {
	var in meshInbox
	now := time.Now()
	in.add(seqSignal(rtcwire.MeshCandidates, 3), now)
	in.add(seqSignal(rtcwire.MeshCandidates, 5), now)
	if got := in.expire(now.Add(meshGapTimeout / 2)); len(got) != 0 {
		t.Fatal("skipped a fresh gap")
	}
	got := in.expire(now.Add(meshGapTimeout))
	if !equalSeqs(seqs(got), []int64{3}) || !in.waiting() {
		t.Fatalf("got %v", seqs(got))
	}
	got = in.expire(now.Add(2 * meshGapTimeout))
	if !equalSeqs(seqs(got), []int64{5}) || in.waiting() {
		t.Fatalf("got %v", seqs(got))
	}
	// A subscribe at seq 0 starts the pair's counter over.
	if got := in.add(seqSignal(rtcwire.MeshSubscribe, 0), now); !equalSeqs(seqs(got), []int64{0}) {
		t.Fatalf("restart: got %v", seqs(got))
	}
}

func TestMeshInboxBounded(t *testing.T) {
	var in meshInbox
	now := time.Now()
	var released int
	for seq := int64(1); seq <= meshHeldMax+1; seq++ {
		released += len(in.add(seqSignal(rtcwire.MeshCandidates, seq), now))
	}
	if released != meshHeldMax+1 || in.waiting() {
		t.Fatalf("released %d, waiting %v", released, in.waiting())
	}
}

func equalSeqs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
