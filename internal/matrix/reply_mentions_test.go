// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"crychic/internal/state"
	"maunium.net/go/mautrix/id"
)

// MSC4142: a reply mentions the users named in its own text plus the sender
// of the replied-to message, once each, and nothing from the replied-to
// message's own m.mentions.
func TestReplyMentionsFollowMSC4142(t *testing.T) {
	t.Parallel()
	const (
		self  = id.UserID("@me:example.org")
		bob   = id.UserID("@bob:example.org")
		carol = id.UserID("@carol:example.org")
	)
	s := &Service{store: state.NewStore()}
	rid := id.RoomID("!r:example.org")
	members := []state.Member{{UserID: bob, DisplayName: "Bob"}, {UserID: carol, DisplayName: "Carol"}}

	tests := []struct {
		name    string
		text    string
		replyTo id.UserID
		want    []id.UserID
	}{
		{"replied-to sender only", "sounds good", bob, []id.UserID{bob}},
		{"explicit mention of the replied-to sender is not repeated", "@bob:example.org sounds good", bob, []id.UserID{bob}},
		{"explicit mention of someone else", "ask @carol:example.org", bob, []id.UserID{carol, bob}},
		{"reply to own message", "and @carol:example.org", self, []id.UserID{carol}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The replied-to message's own mentions are not part of ReplyRef, so
			// they cannot leak into the reply.
			rel, mentions := s.relatesTo(rid, Relation{ReplyTo: &state.ReplyRef{EventID: "$orig", Sender: tt.replyTo}})
			base := BuildTextContentFull(tt.text, true, nil, members)
			got := composeMessageContent(base, rel, mentions, nil, self)
			if !slices.Equal(got.Mentions.UserIDs, tt.want) || got.Mentions.Room {
				t.Fatalf("mentions = %+v, want %v", got.Mentions, tt.want)
			}
		})
	}
}
