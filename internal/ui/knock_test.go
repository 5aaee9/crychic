// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

func TestUnjoinedDetailsOffersRequestToJoin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rule       event.JoinRule
		membership event.Membership
		want       []string
		notWant    []string
	}{
		{
			name:    "knock",
			rule:    event.JoinRuleKnock,
			want:    []string{"Request to Join", "Message"},
			notWant: []string{"Join", "Request sent"},
		},
		{
			name:    "knock_restricted tries a join first",
			rule:    event.JoinRuleKnockRestricted,
			want:    []string{"Join"},
			notWant: []string{"Request to Join", "Message"},
		},
		{
			name:       "pending request",
			rule:       event.JoinRuleKnock,
			membership: event.MembershipKnock,
			want:       []string{"Request sent", "Withdraw Request"},
			notWant:    []string{"Request to Join", "Message"},
		},
		{
			name:       "accepted request is an invite",
			rule:       event.JoinRuleKnock,
			membership: event.MembershipInvite,
			want:       []string{"Join"},
			notWant:    []string{"Request to Join", "Request sent"},
		},
		{
			name:    "public",
			rule:    event.JoinRulePublic,
			want:    []string{"Join"},
			notWant: []string{"Request to Join", "Message"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newMutualRoomsUITestApp(t, "en-US")
			a.detailsData.Set(&matrix.RoomDetails{
				ID:         "!k:example.org",
				Name:       "Knock Room",
				Abbr:       "K",
				JoinRule:   tc.rule,
				Unjoined:   true,
				JoinTarget: "!k:example.org",
				Membership: tc.membership,
			})
			a.detailsRoom.Set(id.RoomID("!k:example.org"))
			app.Advance(0)
			texts := app.Texts()
			for _, w := range tc.want {
				if !slices.Contains(texts, w) {
					t.Errorf("missing %q in %q", w, texts)
				}
			}
			for _, w := range tc.notWant {
				if slices.Contains(texts, w) {
					t.Errorf("unexpected %q in %q", w, texts)
				}
			}
		})
	}
}

func newKnockModeratorTestApp(t *testing.T, caps matrix.RoomModerationCaps) (*App, *nsgotest.App, func() []string) {
	t.Helper()
	a, app := newMutualRoomsUITestApp(t, "en-US")
	var mu sync.Mutex
	pending := []matrix.KnockRequest{
		{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A", Reason: "We met at the meetup"},
		{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B"},
	}
	var calls []string
	remove := func(uid id.UserID) {
		pending = slices.DeleteFunc(pending, func(r matrix.KnockRequest) bool { return r.UserID == uid })
	}
	a.knockHooks = &knockTestHooks{
		requests: func(roomID id.RoomID) []matrix.KnockRequest {
			if roomID != "!r1:example.org" {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(pending)
		},
		caps: func(id.RoomID) matrix.RoomModerationCaps { return caps },
		approve: func(_ context.Context, roomID id.RoomID, userID id.UserID) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, "approve "+string(roomID)+" "+string(userID))
			remove(userID)
			return nil
		},
		deny: func(_ context.Context, roomID id.RoomID, userID id.UserID) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, "deny "+string(roomID)+" "+string(userID))
			remove(userID)
			return nil
		},
	}
	a.NotifyStateChanged()
	app.Advance(0)
	return a, app, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestKnockRequestsBannerOpensRequests(t *testing.T) {
	a, app, calls := newKnockModeratorTestApp(t, matrix.RoomModerationCaps{OwnPowerLevel: 100, CanInvite: true, CanKick: true})
	requireTexts(t, app, "2 people are asking to join")
	a.openRightPane("members")
	app.Advance(0)
	requireTexts(t, app, "2 requests to join")

	app.Press("id:knock-requests-banner")
	app.Advance(0)
	if got, _ := modalPayload[id.RoomID](a, "knock-requests"); got != "!r1:example.org" {
		t.Fatalf("dialog room = %q", got)
	}
	requireTexts(t, app, "Requests to Join", "Alice", "@alice:example.org  |  We met at the meetup", "Bob", "@bob:example.org")

	app.Press("id:knock-request-alice >> text:Approve")
	app.Advance(0)
	waitUntil(t, app, "approve", func() bool { return len(calls()) == 1 })
	a.NotifyStateChanged()
	app.Advance(0)
	app.Press("id:knock-request-bob >> text:Deny")
	app.Advance(0)
	waitUntil(t, app, "deny", func() bool { return len(calls()) == 2 })
	want := []string{"approve !r1:example.org @alice:example.org", "deny !r1:example.org @bob:example.org"}
	if got := calls(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v", got)
	}
	a.NotifyStateChanged()
	app.Advance(0)
	requireTexts(t, app, "No one is asking to join this room.")
	if slices.Contains(app.Texts(), "1 person is asking to join") {
		t.Fatal("banner still shown after every request was answered")
	}
}

func TestKnockRequestsFollowPowerLevel(t *testing.T) {
	t.Run("no moderation rights", func(t *testing.T) {
		_, app, _ := newKnockModeratorTestApp(t, matrix.RoomModerationCaps{})
		if n := len(app.Query("id:knock-requests-banner")); n != 0 {
			t.Fatalf("banners = %d, want 0", n)
		}
	})
	t.Run("invite only", func(t *testing.T) {
		a, app, _ := newKnockModeratorTestApp(t, matrix.RoomModerationCaps{OwnPowerLevel: 0, CanInvite: true})
		a.openKnockRequestsDialog("!r1:example.org")
		app.Advance(0)
		if n := len(app.Query("id:knock-request-alice >> text:Approve")); n != 1 {
			t.Fatalf("approve buttons = %d, want 1", n)
		}
		if n := len(app.Query("id:knock-request-alice >> text:Deny")); n != 0 {
			t.Fatalf("deny buttons = %d, want 0", n)
		}
	})
}
