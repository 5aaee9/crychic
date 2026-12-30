// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/matrix/mxlink"
	"crychic/internal/state"
)

func TestBuildTextContentWithMentions(t *testing.T) {
	t.Parallel()
	members := []state.Member{
		{UserID: "@alice_1:example.org", DisplayName: "Alice"},
	}
	c := BuildTextContentFull("hey @alice_1:example.org, check this!", true, nil, members)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format for mention, got %q", c.Format)
	}
	if !strings.Contains(c.FormattedBody, `<a href="https://matrix.to/#/@alice_1:example.org">Alice</a>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}
	if c.Mentions == nil || len(c.Mentions.UserIDs) != 1 || c.Mentions.UserIDs[0] != "@alice_1:example.org" {
		t.Fatalf("expected m.mentions.user_ids to contain @alice_1:example.org, got %+v", c.Mentions)
	}

	// Emails and inline code must NOT trigger mentions.
	plain := BuildTextContentFull("email test@example.org or `@alice_1:example.org`", true, nil, members)
	if plain.Mentions != nil && len(plain.Mentions.UserIDs) > 0 {
		t.Fatalf("expected no mentions for email/code, got %+v", plain.Mentions)
	}
}

func TestBuildTextContentRoomMention(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text     string
		want     bool
		wantBody string
	}{
		{"@room", true, "@room"},
		{"hi @room.", true, "hi @room."},
		{"(@room) look", true, "(@room) look"},
		{"`@room`", false, "@room"},
		{"@room:example.org", false, "@room:example.org"},
		{"foo@room", false, "foo@room"},
		{"@roommate", false, "@roommate"},
	} {
		c := BuildTextContentFull(tc.text, true, nil, nil)
		got := c.Mentions != nil && c.Mentions.Room
		if got != tc.want {
			t.Errorf("%q: Mentions.Room = %v, want %v", tc.text, got, tc.want)
		}
		if c.Body != tc.wantBody {
			t.Errorf("%q: body = %q, want %q", tc.text, c.Body, tc.wantBody)
		}
	}
}

func TestSplitBareRoomAliasesAndMarkdown(t *testing.T) {
	t.Parallel()
	segs := mxlink.SplitBareRefs("Join #general_chat:foo.bar, or (#space:example.org)!")
	var aliases []string
	for _, s := range segs {
		if s.Room != "" {
			aliases = append(aliases, s.Room)
		}
	}
	if len(aliases) != 2 || aliases[0] != "#general_chat:foo.bar" || aliases[1] != "#space:example.org" {
		t.Fatalf("unexpected bare room aliases: %+v (segs=%+v)", aliases, segs)
	}

	c := BuildTextContentFull("See #general_chat:foo.bar and `#code:foo.bar`", true, nil, nil)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format for room alias, got %q", c.Format)
	}
	if !strings.Contains(c.FormattedBody, `<a href="https://matrix.to/#/%23general_chat:foo.bar">#general_chat:foo.bar</a>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}
	if strings.Contains(c.FormattedBody, `code:foo.bar"`) {
		t.Fatalf("code span room alias must not be linkified: %q", c.FormattedBody)
	}
}

func TestUserMentionLinkIsPercentEncoded(t *testing.T) {
	t.Parallel()
	c := BuildTextContentFull("@team/alice:example.org", true, nil, []state.Member{{UserID: "@team/alice:example.org", DisplayName: "Alice"}})
	if want := `<a href="https://matrix.to/#/@team%2Falice:example.org">Alice</a>`; c.FormattedBody != want {
		t.Fatalf("link = %q, want %q", c.FormattedBody, want)
	}
}

// A pill carries the member's own name, not the user ID that disambiguation
// adds to it.
func TestBuildTextContentMentionOfDisambiguatedMember(t *testing.T) {
	t.Parallel()
	members := []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice (@alice:example.org)"}}
	c := BuildTextContentFull("hi @alice:example.org", true, nil, members)
	if !strings.Contains(c.FormattedBody, `<a href="https://matrix.to/#/@alice:example.org">Alice</a>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}
}
