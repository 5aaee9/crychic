// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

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
