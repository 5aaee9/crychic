// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"testing"

	"crychic/internal/matrix"
)

// A member is heard over full mesh only when its SFU audio is out of reach.
func TestWantMesh(t *testing.T) {
	sfu := matrix.CallSFU{URL: "wss://sfu.example"}
	meshOnly := matrix.CallMember{MemberID: "a", FullMesh: true}
	both := matrix.CallMember{MemberID: "b", FullMesh: true, SFU: sfu}
	sfuOnly := matrix.CallMember{MemberID: "c", SFU: sfu}
	for _, tc := range []struct {
		name    string
		session *matrix.CallSession
		mesh    bool
		want    map[string]bool
	}{
		{"on an SFU", &matrix.CallSession{SFU: sfu, FullMesh: true}, true, map[string]bool{"a": true}},
		{"without an SFU", &matrix.CallSession{FullMesh: true}, true, map[string]bool{"a": true, "b": true}},
		{"not publishing full mesh", &matrix.CallSession{SFU: sfu}, false, map[string]bool{}},
	} {
		k := &call{session: tc.session}
		if tc.mesh {
			k.mesh = &mesh{}
		}
		for _, m := range []matrix.CallMember{meshOnly, both, sfuOnly} {
			if got := k.wantMesh(m); got != tc.want[m.MemberID] {
				t.Errorf("%s: wantMesh(%s) = %v", tc.name, m.MemberID, got)
			}
		}
	}
}
