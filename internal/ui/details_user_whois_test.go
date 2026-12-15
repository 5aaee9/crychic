// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

func TestUserDetailsAdminSessions(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.adminWhoisFn = func(_ context.Context, userID id.UserID) ([]matrix.WhoisSession, bool, error) {
		if userID != "@bob:example.org" {
			t.Errorf("userID = %s", userID)
		}
		return []matrix.WhoisSession{
			{DeviceID: "BOBPHONE", IP: "203.0.113.7", LastSeen: time.Date(2026, 12, 1, 9, 30, 0, 0, time.Local), UserAgent: "Element"},
		}, true, nil
	}
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob"})
	waitUntil(t, app, "sessions shown", func() bool { return app.Exists("id:user-details-admin-sessions") })
	requireTexts(t, app, "Sessions Seen by Server", "BOBPHONE", "203.0.113.7 · Dec 1 9:30 AM · Element")
}

func TestUserDetailsAdminSessionsHidden(t *testing.T) {
	for name, tc := range map[string]struct {
		user  id.UserID
		self  bool
		probe bool
	}{
		"not admin": {user: "@bob:example.org", probe: true},
		"remote":    {user: "@bob:other.example"},
		"self":      {user: "@me:example.org", self: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, app := newMutualRoomsUITestApp(t, "en-US")
			var probes atomic.Int32
			a.adminWhoisFn = func(context.Context, id.UserID) ([]matrix.WhoisSession, bool, error) {
				probes.Add(1)
				return nil, false, nil
			}
			openTestUserDetails(a, app, &matrix.UserDetails{UserID: tc.user, DisplayName: "Bob", IsSelf: tc.self})
			requireTexts(t, app, "Bob")
			app.Settle()
			if app.Exists("id:user-details-admin-sessions") {
				t.Fatal("the sessions group should be hidden")
			}
			if probed := probes.Load() > 0; probed != tc.probe {
				t.Fatalf("probed = %v, want %v", probed, tc.probe)
			}
		})
	}
}
