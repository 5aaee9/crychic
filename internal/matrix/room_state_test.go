// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

// testRoomState returns the state of rooms with these members, without a
// database behind it.
func testRoomState(members map[id.RoomID]map[id.UserID]memberMeta) *roomStateCache {
	c := newRoomStateCache(func() *hicli.HiClient { return nil })
	for roomID, metas := range members {
		for uid, meta := range metas {
			c.SetMember(roomID, uid, meta, false)
		}
	}
	return c
}

func roomStateEvent(row database.EventRowID, typ event.Type, key, content string) *database.Event {
	return &database.Event{
		RowID: row, ID: id.EventID("$" + typ.Type + key), Sender: "@alice:example.org",
		Type: typ.Type, StateKey: &key, Content: []byte(content),
	}
}

// One batch can bring the members, the power levels and the creator together,
// and the member list it returns reflects all of them.
func TestRoomStateApplySync(t *testing.T) {
	t.Parallel()
	const room = id.RoomID("!room:example.org")
	c := testRoomState(nil)
	sr := &jsoncmd.SyncRoom{
		Events: []*database.Event{
			nil,
			roomStateEvent(1, event.StateMember, "@alice:example.org", `{"membership":"join","displayname":"Alice"}`),
			roomStateEvent(2, event.StateMember, "@bob:example.org", `{"membership":"join","displayname":"Alice"}`),
			roomStateEvent(3, event.StateMember, "@bob:example.org", `{"membership":"join","displayname":"Bob"}`),
			roomStateEvent(4, event.StatePowerLevels, "", `{"users":{"@bob:example.org":50},"events_default":10}`),
			roomStateEvent(5, event.StateCreate, "", `{"room_version":"12"}`),
		},
		State: map[event.Type]map[string]database.EventRowID{
			event.StateMember:      {"@alice:example.org": 1, "@bob:example.org": 3},
			event.StatePowerLevels: {"": 4},
			event.StateCreate:      {"": 5},
		},
	}
	members, changed := c.ApplySync(room, sr, false)
	if !changed || len(members) != 2 {
		t.Fatalf("members = %+v, changed %v", members, changed)
	}
	if a := members[0]; a.UserID != "@alice:example.org" || !a.IsCreator || a.DisplayName != "Alice" {
		t.Errorf("creator = %+v", a)
	}
	if b := members[1]; b.DisplayName != "Bob" || b.PowerLevel != 50 || b.IsCreator || b.IsMuted {
		t.Errorf("bob = %+v", b)
	}

	members, changed = c.ApplySync(room, &jsoncmd.SyncRoom{
		Events: []*database.Event{roomStateEvent(6, event.StateJoinRules, "", `{"join_rule":"public"}`)},
		State:  map[event.Type]map[string]database.EventRowID{event.StateJoinRules: {"": 6}},
	}, false)
	if changed || members != nil {
		t.Errorf("a join rule changed the members: %+v", members)
	}
	if got := c.JoinRule(room); got != event.JoinRulePublic {
		t.Errorf("join rule = %q", got)
	}
}

// Evicting a room keeps what no reload brings back; leaving it drops all.
func TestRoomStateEvictAndDrop(t *testing.T) {
	t.Parallel()
	const room = id.RoomID("!room:example.org")
	c := testRoomState(map[id.RoomID]map[id.UserID]memberMeta{room: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}}})
	c.Put(room, roomStateEvent(1, event.StateHistoryVisibility, "", `{"history_visibility":"joined"}`))
	c.Put(room, roomStateEvent(2, event.StateThirdPartyInvite, "token", `{"public_key":"key"}`))
	c.SetPowerLevels(room, &event.PowerLevelsEventContent{}, false)
	c.SetJoinRule(room, event.JoinRuleKnock)
	c.SetCanonicalAlias(room, event.CanonicalAliasEventContent{Alias: "#room:example.org"})

	c.Evict([]id.RoomID{room})
	if _, known := c.Membership(room, "@alice:example.org"); known || c.ThirdPartyInviteCount(room) != 0 || c.PowerLevels(t.Context(), room) != nil {
		t.Error("evicted room kept its members, invites or power levels")
	}
	rule, aliases, hasAliases := c.Pending(room)
	if hv, ok := c.HistoryVisibility(room); rule != event.JoinRuleKnock || !hasAliases || aliases.Alias != "#room:example.org" || !ok || hv.value != event.HistoryVisibilityJoined {
		t.Errorf("evicted room lost rule %q, aliases %+v or visibility %+v", rule, aliases, hv)
	}

	c.Drop([]id.RoomID{room})
	rule, _, hasAliases = c.Pending(room)
	if _, ok := c.HistoryVisibility(room); rule != "" || hasAliases || ok {
		t.Error("left room kept its state")
	}
}

// Readers see a batch whole: a clash labels both members or neither.
func TestRoomStateBatchIsAtomic(t *testing.T) {
	t.Parallel()
	const room = id.RoomID("!room:example.org")
	c := testRoomState(nil)
	batch := func(name string) []*database.Event {
		content := `{"membership":"join","displayname":"` + name + `"}`
		return []*database.Event{
			roomStateEvent(1, event.StateMember, "@alice:example.org", content),
			roomStateEvent(2, event.StateMember, "@bob:example.org", content),
		}
	}
	first, second := batch("One"), batch("Two")
	c.Apply(room, first, false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 500 {
			c.Apply(room, second, false)
			c.Apply(room, first, false)
		}
	}()
	for {
		p := c.Profiles(room)
		a, b := p["@alice:example.org"].Name, p["@bob:example.org"].Name
		if one := a == "One (@alice:example.org)" && b == "One (@bob:example.org)"; !one && (a != "Two (@alice:example.org)" || b != "Two (@bob:example.org)") {
			t.Fatalf("torn batch: %q, %q", a, b)
		}
		select {
		case <-done:
			return
		default:
		}
	}
}
