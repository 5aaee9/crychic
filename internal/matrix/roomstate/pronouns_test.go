// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestMemberPronouns(t *testing.T) {
	t.Parallel()
	const (
		room  = id.RoomID("!room:example.org")
		alice = id.UserID("@alice:example.org")
		bob   = id.UserID("@bob:example.org")
	)
	c := newTestCache(nil)
	c.Put(room, stateEvent(1, event.StateMember, string(alice), `{"membership":"join","displayname":"Alice","com.girlkisserwx.pronouns":{"summary":"she/her"}}`))
	c.Put(room, stateEvent(2, event.StateMember, string(bob), `{"membership":"join","displayname":"Bob","io.fsky.nyx.pronouns":[{"language":"en","summary":"they/them"}]}`))
	c.Put(room, stateEvent(5, event.StateMember, "@stable:example.org", `{"membership":"join","displayname":"Stable","m.pronouns":{"summary":"ignored"}}`))
	if members := c.Members(room, false); len(members) != 3 {
		t.Fatalf("members = %+v", members)
	}
	for uid, want := range map[id.UserID]string{alice: "she/her", bob: "they/them", "@stable:example.org": ""} {
		meta, ok := c.Member(room, uid)
		if !ok || meta.Pronouns != want {
			t.Errorf("member %s pronouns = %q, ok=%v; want %q", uid, meta.Pronouns, ok, want)
		}
	}

	// Leaving keeps the historical pronouns; a new join without them clears them.
	c.Put(room, stateEvent(3, event.StateMember, string(alice), `{"membership":"leave"}`))
	if meta, ok := c.Member(room, alice); !ok || meta.Pronouns != "she/her" {
		t.Fatalf("left member pronouns = %q, ok=%v", meta.Pronouns, ok)
	}
	c.Put(room, stateEvent(4, event.StateMember, string(alice), `{"membership":"join","displayname":"Alice"}`))
	if meta, ok := c.Member(room, alice); !ok || meta.Pronouns != "" {
		t.Fatalf("rejoined member pronouns = %q, ok=%v", meta.Pronouns, ok)
	}
}
