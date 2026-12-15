// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import "testing"

// The vector comes from MSC4195's appendix.
func TestParticipantIdentity(t *testing.T) {
	if got := participantIdentity("@alice:example.com", "memberABC"); got != "M3VnsLXrkbxIDINXO64u8PZzFyD9ZYFiQULR2dshWYs" {
		t.Fatalf("got %s", got)
	}
}
