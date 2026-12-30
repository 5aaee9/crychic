// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestUserDetailsCloseCancelsWhois(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	a.adminWhoisFn = func(ctx context.Context, _ id.UserID) ([]matrix.WhoisSession, bool, error) {
		started <- ctx
		select {
		case <-ctx.Done():
		case <-release:
		}
		return nil, false, ctx.Err()
	}
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob"})
	waitUntil(t, app, "WHOIS request", func() bool { return len(started) > 0 })
	ctx := <-started
	if ctx.Err() != nil {
		t.Fatal("WHOIS cancelled while details were open")
	}
	app.Key("escape")
	app.Advance(time.Second)
	if app.Exists("id:user-details-scroll") {
		t.Fatal("user details did not close")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("WHOIS context after closing details: %v", ctx.Err())
	}
}

func TestUserDetailsWhoisAfterAccountSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _, bob, app := newMultiAccountTestApp(t)
		a.accountModerationAPI = &fakeAccountModeration{}
		a.mutualRoomsFn = func(context.Context, id.UserID) (*matrix.MutualRoomsResult, error) {
			return &matrix.MutualRoomsResult{}, nil
		}
		a.getUserProfileFn = func(context.Context, id.UserID, id.RoomID) (matrix.UserProfile, error) {
			return matrix.UserProfile{}, nil
		}
		a.getUserEncryptionInfoFn = func(context.Context, id.UserID) (*matrix.UserEncryptionInfo, error) {
			return &matrix.UserEncryptionInfo{}, nil
		}
		release := make(chan struct{})
		var started bool
		a.adminWhoisFn = func(_ context.Context, user id.UserID) ([]matrix.WhoisSession, bool, error) {
			if user == "@bob:example.org" {
				started = true
				select {
				case <-release:
				case <-t.Context().Done():
				}
				return []matrix.WhoisSession{{DeviceID: "BOBPHONE"}}, true, nil
			}
			return []matrix.WhoisSession{{DeviceID: "ALICEPHONE"}}, true, nil
		}
		openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob"})
		synctest.Wait()
		if !started {
			t.Fatal("Alice's WHOIS request did not start")
		}
		if !a.switchAccount(bob.ID) {
			t.Fatal("switch to Bob failed")
		}
		app.Settle()
		openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@alice:example.org", DisplayName: "Alice"})
		waitUntil(t, app, "Bob's WHOIS result", func() bool { return app.Exists("text:ALICEPHONE") })
		close(release)
		synctest.Wait()
		app.Settle()
		requireTexts(t, app, "ALICEPHONE")
		if app.Exists("text:BOBPHONE") {
			t.Fatal("Alice's WHOIS result appeared in Bob's session")
		}
	})
}
