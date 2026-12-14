// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import "testing"

func TestSlidingLazyWildcardThirdPartyInvite(t *testing.T) {
	for _, m := range slidingLazyWildcardState {
		if m.Type != nil && *m.Type == "m.room.third_party_invite" && m.StateKey == nil {
			return
		}
	}
	t.Fatal("missing wildcard state for m.room.third_party_invite")
}
