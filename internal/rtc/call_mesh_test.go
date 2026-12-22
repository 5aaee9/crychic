// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"testing"

	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

// A member is heard over full mesh only when its SFU audio is out of reach.
func TestWantMesh(t *testing.T) {
	sfu := calls.CallSFU{URL: "wss://sfu.example"}
	meshOnly := calls.CallMember{MemberID: "a", FullMesh: true}
	both := calls.CallMember{MemberID: "b", FullMesh: true, SFU: sfu}
	sfuOnly := calls.CallMember{MemberID: "c", SFU: sfu}
	for _, tc := range []struct {
		name    string
		session *calls.CallSession
		mesh    bool
		want    map[string]bool
	}{
		{"on an SFU", &calls.CallSession{SFU: sfu, FullMesh: true}, true, map[string]bool{"a": true}},
		{"without an SFU", &calls.CallSession{FullMesh: true}, true, map[string]bool{"a": true, "b": true}},
		{"not publishing full mesh", &calls.CallSession{SFU: sfu}, false, map[string]bool{}},
	} {
		k := &call{session: tc.session}
		if tc.mesh {
			k.mesh = &mesh{}
		}
		for _, m := range []calls.CallMember{meshOnly, both, sfuOnly} {
			if got := k.wantMesh(m); got != tc.want[m.MemberID] {
				t.Errorf("%s: wantMesh(%s) = %v", tc.name, m.MemberID, got)
			}
		}
	}
}

func TestDirectCallMode(t *testing.T) {
	sfu := calls.CallSFU{URL: "wss://sfu.example"}
	for _, tc := range []struct {
		name   string
		sess   *calls.CallSession
		active bool
		want   state.DirectCallMode
	}{
		{"sfu only", &calls.CallSession{SFU: sfu}, false, state.DirectCallNone},
		{"mesh only direct", &calls.CallSession{FullMesh: true}, false, state.DirectCallDirect},
		{"mesh only relayed", &calls.CallSession{FullMesh: true, FullMeshRelayOnly: true}, false, state.DirectCallRelayed},
		{"sfu alongside idle", &calls.CallSession{SFU: sfu, FullMesh: true}, false, state.DirectCallNone},
		{"sfu alongside active direct", &calls.CallSession{SFU: sfu, FullMesh: true}, true, state.DirectCallDirect},
		{"sfu alongside active relayed", &calls.CallSession{SFU: sfu, FullMesh: true, FullMeshRelayOnly: true}, true, state.DirectCallRelayed},
	} {
		k := &call{session: tc.sess}
		if got := k.directCallMode(tc.active); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
