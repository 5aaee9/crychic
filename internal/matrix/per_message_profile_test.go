// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"strings"
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestConvertEventPerMessageProfile(t *testing.T) {
	rid := id.RoomID("!pmp:example.org")
	sender := id.UserID("@alice:example.org")
	s := &Service{roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		rid: {sender: {DisplayName: "Alice", AvatarMXC: "mxc://example.org/account", Membership: "join"}},
	})}
	content, err := json.Marshal(map[string]any{
		"msgtype":        "m.text",
		"body":           "Persona: hello",
		"format":         "org.matrix.custom.html",
		"formatted_body": `<strong data-mx-profile-fallback>Persona: </strong>hello`,
		"com.beeper.per_message_profile": map[string]any{
			"id":           "persona-1",
			"displayname":  "Persona",
			"avatar_url":   "mxc://example.org/profile",
			"has_fallback": true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	msg := s.convertEvent(&database.Event{
		ID: "$pmp", RoomID: rid, Sender: sender, Type: event.EventMessage.Type, Content: content,
	})
	if msg == nil {
		t.Fatal("convertEvent returned nil")
	}
	if msg.SenderName != "Alice" || msg.SenderAvatarMXC != "mxc://example.org/account" {
		t.Fatalf("raw account = %q %q, want Alice's account", msg.SenderName, msg.SenderAvatarMXC)
	}
	if msg.DisplayName() != "Alice" || msg.Avatar() != "mxc://example.org/account" {
		t.Fatalf("account interface = %q %q", msg.DisplayName(), msg.Avatar())
	}
	meta := msg.DisplayAccount()
	if meta.DisplayName() != "Persona" || meta.Abbr() != "P" || meta.Avatar() != "mxc://example.org/profile" {
		t.Fatalf("timeline meta = %q %q %q", meta.DisplayName(), meta.Abbr(), meta.Avatar())
	}
	if msg.DisplayName() != "Alice" {
		t.Fatalf("account name = %q, want Alice", msg.DisplayName())
	}
	if msg.Body != "Persona: hello" || !strings.Contains(msg.FormattedBody, "data-mx-profile-fallback") {
		t.Fatalf("raw body changed: %q / %q", msg.Body, msg.FormattedBody)
	}
	if msg.PerMessageProfile == nil || msg.PerMessageProfile.ID != "persona-1" {
		t.Fatalf("profile = %+v", msg.PerMessageProfile)
	}
}

func TestPerMessageProfileStableAndFallbacks(t *testing.T) {
	rid := id.RoomID("!pmp-fallback:example.org")
	sender := id.UserID("@alice:example.org")
	s := &Service{roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		rid: {sender: {DisplayName: "Alice", AvatarMXC: "mxc://example.org/alice", Membership: "join"}},
	})}
	convert := func(content string) *state.Message {
		t.Helper()
		msg := s.convertEvent(&database.Event{
			ID: "$m", RoomID: rid, Sender: sender, Type: event.EventMessage.Type, Content: []byte(content),
		})
		if msg == nil {
			t.Fatal("convertEvent returned nil")
		}
		return msg
	}

	t.Run("stable wins and unstable is read", func(t *testing.T) {
		msg := convert(`{"msgtype":"m.text","body":"stable: hi","m.per_message_profile":{"id":"one","displayname":"stable","has_fallback":true},"com.beeper.per_message_profile":{"id":"two","displayname":"unstable"}}`)
		if msg.DisplayAccount().DisplayName() != "stable" || msg.Body != "stable: hi" || msg.PerMessageProfile.ID != "one" {
			t.Fatalf("stable key: name=%q body=%q profile=%+v", msg.DisplayAccount().DisplayName(), msg.Body, msg.PerMessageProfile)
		}
		if msg.SenderName != "Alice" {
			t.Fatalf("raw sender name changed: %q", msg.SenderName)
		}
		msg = convert(`{"msgtype":"m.text","body":"com.beeper.per_message_profile","com.beeper.per_message_profile":{"id":"two","displayname":"unstable"}}`)
		if msg.DisplayAccount().DisplayName() != "unstable" || msg.DisplayName() != "Alice" || msg.DisplayAccount().Avatar() != "mxc://example.org/alice" {
			t.Fatalf("unstable key: %+v", msg)
		}
	})

	t.Run("omitted fields fall back and empty avatar clears", func(t *testing.T) {
		msg := convert(`{"msgtype":"m.text","body":"hi","m.per_message_profile":{"id":"fallback","displayname":"","avatar_url":"mxc://example.org/nope"}}`)
		if msg.DisplayAccount().DisplayName() != "Alice" || msg.DisplayAccount().Avatar() != "mxc://example.org/nope" {
			t.Fatalf("displayname fallback: name=%q avatar=%q", msg.DisplayAccount().DisplayName(), msg.DisplayAccount().Avatar())
		}
		msg = convert(`{"msgtype":"m.text","body":"hi","m.per_message_profile":{"id":"clear","displayname":"persona","avatar_url":""}}`)
		if msg.DisplayAccount().DisplayName() != "persona" || msg.DisplayAccount().Avatar() != "" {
			t.Fatalf("empty avatar: name=%q avatar=%q", msg.DisplayAccount().DisplayName(), msg.DisplayAccount().Avatar())
		}
		msg = convert(`{"msgtype":"m.text","body":"hi","m.per_message_profile":{"id":"bad-avatar","displayname":"persona","avatar_url":"https://example.org/a.png"}}`)
		if msg.DisplayAccount().Avatar() != "mxc://example.org/alice" {
			t.Fatalf("non-mxc avatar = %q, want account avatar", msg.DisplayAccount().Avatar())
		}
	})

	t.Run("missing id and fallback flag rules", func(t *testing.T) {
		msg := convert(`{"msgtype":"m.text","body":"hi","m.per_message_profile":{"displayname":"persona"}}`)
		if msg.PerMessageProfile != nil || msg.DisplayAccount().DisplayName() != "Alice" {
			t.Fatalf("missing id accepted: profile=%+v name=%q", msg.PerMessageProfile, msg.DisplayAccount().DisplayName())
		}
		msg = convert(`{"msgtype":"m.text","body":"persona: hi","m.per_message_profile":{"id":"nofallback","displayname":"persona"}}`)
		if msg.Body != "persona: hi" {
			t.Fatalf("fallback stripped without has_fallback: %q", msg.Body)
		}
	})

}

func TestPerMessageProfileEdit(t *testing.T) {
	rid := id.RoomID("!pmp-edit:example.org")
	sender := id.UserID("@alice:example.org")
	s := &Service{
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {sender: {DisplayName: "Alice", AvatarMXC: "mxc://example.org/alice", Membership: "join"}},
		}),
		eventCache: newEventLRU(8),
	}
	s.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$edit", RoomID: rid, Sender: sender, Type: event.EventMessage.Type,
		RelatesTo: "$m", RelationType: event.RelReplace,
		Content: []byte(`{"msgtype":"m.text","body":"* cat: edited","m.new_content":{"msgtype":"m.text","body":"cat: edited","m.per_message_profile":{"id":"cat","displayname":"cat","has_fallback":true}},"m.relates_to":{"rel_type":"m.replace","event_id":"$m"}}`),
	})
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$m", RoomID: rid, Sender: sender, Type: event.EventMessage.Type,
		Content:       []byte(`{"msgtype":"m.text","body":"hello","m.per_message_profile":{"id":"dog","displayname":"dog"}}`),
		LastEditRowID: 2,
	})
	if msg == nil || msg.DisplayAccount().DisplayName() != "cat" || msg.Body != "cat: edited" || msg.PerMessageProfile.ID != "cat" {
		t.Fatalf("edited profile = %+v", msg)
	}
	if msg.SenderName != "Alice" || msg.DisplayName() != "Alice" {
		t.Fatalf("account name lost on edit: raw=%q meta=%q", msg.SenderName, msg.DisplayName())
	}
}
