// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func TestNFCInviteAutoAcceptTTL(t *testing.T) {
	t.Parallel()
	var a nfcInviteAutoAccept
	base := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	peer := id.UserID("@bob:example.org")

	a.add(peer, base)
	if !a.take(peer, base.Add(10*time.Second)) {
		t.Fatal("expected pending invite to be taken before TTL")
	}
	// One-shot: second take returns false.
	if a.take(peer, base.Add(11*time.Second)) {
		t.Fatal("expected one-shot pending invite to be consumed")
	}

	// Expired entry returns false.
	a.add(peer, base)
	if a.take(peer, base.Add(nfcInviteAutoAcceptTTL+time.Second)) {
		t.Fatal("expected expired pending invite to return false")
	}
}
