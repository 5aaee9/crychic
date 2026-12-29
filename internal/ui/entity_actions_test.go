// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestEntityModerationActions(t *testing.T) {
	a := &App{}
	caps := matrix.RoomModerationCaps{OwnPowerLevel: 50, CanChangePowerLevels: true, CanKick: true, CanBan: true}
	for _, tc := range []struct {
		name       string
		membership event.Membership
		level      int
		creator    bool
		want       string
	}{
		{"joined", event.MembershipJoin, 0, false, "permissions:mute permissions / removal:kick ban"},
		{"peer", event.MembershipJoin, 50, false, ""},
		{"creator", event.MembershipJoin, 0, true, ""},
		{"banned", event.MembershipBan, 0, false, ""},
		{"left", event.MembershipLeave, 0, false, "removal:ban"},
		{"unknown", "", 0, false, "removal:ban"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := moderationFor(caps, tc.membership, tc.level, tc.creator)
			actions := a.moderationActions("!room:example.org", "@bob:example.org", mod, func() string { return "Bob" }, nil)
			if got := menuLayout(actions.sections()); got != tc.want {
				t.Fatalf("moderation = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEntityUserActions(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	a := &App{store: state.NewStore()}
	a.store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Rooms[room] = &state.Room{ID: room}
	})
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(1))
		a.selectedRoom = core.NewSignal(cx, room)
		return core.View{}
	})
	var chat directChatAction
	check := func(self bool, want string) {
		t.Helper()
		actions := a.userActions("@bob:example.org", self, func() directChatAction { return chat }, nil)
		section := actionSection("user", actions.directChat, actions.mention, actions.copyID, actions.report)
		if got := menuLayout([]menuSection{section}); got != want {
			t.Fatalf("user actions = %q, want %q", got, want)
		}
	}
	check(false, "user:direct-chat mention copy-id report")
	check(true, "user:mention copy-id")
	a.canSendInRoomFn = func(id.RoomID) bool { return false }
	check(false, "user:direct-chat copy-id report")
	a.canSendInRoomFn = nil
	a.selectedRoom.Set("!unknown:example.org")
	check(false, "user:direct-chat copy-id report")
	a.store.WithLock(func(st *state.Store) { st.Account.IsGuest = true })
	a.rev.Set(2)
	check(false, "user:copy-id report")
	chat.existing = room
	check(false, "user:direct-chat copy-id report")
}

func TestEntityRoomActions(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	a := &App{store: state.NewStore()}
	a.store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Rooms[room] = &state.Room{ID: room, CanonicalAlias: "#chat:example.org"}
		st.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", IsSpace: true}
		st.LeftRooms["!left:example.org"] = &state.LeftRoom{Room: state.Room{ID: "!left:example.org"}}
	})
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(1))
		return core.View{}
	})
	check := func(target, want string) {
		t.Helper()
		sections := a.roomMenuSections(a.resolveRoomTarget(target, ""), "$event", nil)
		if got := menuLayout(sections); got != want {
			t.Fatalf("%s actions = %q, want %q", target, got, want)
		}
	}
	check("#chat:example.org", "room:jump open details favourite / share:copy-address copy-link copy-id report / danger:leave")
	check("!space:example.org", "room:open details / share:copy-link copy-id report")
	check("!left:example.org", "room:jump open details / share:copy-link copy-id report")
	check("!unknown:example.org", "room:open / share:copy-id")
	check("#unknown:example.org", "room:open / share:copy-address")
	a.store.WithLock(func(st *state.Store) { st.Account.IsGuest = true })
	a.rev.Set(2)
	check(string(room), "room:jump open details / share:copy-address copy-link copy-id report / danger:leave")
}

func TestEntityPillDisplayMemo(t *testing.T) {
	const (
		room  = id.RoomID("!room:example.org")
		alice = id.UserID("@alice:example.org")
		bob   = id.UserID("@bob:example.org")
	)
	a := &App{store: state.NewStore()}
	a.store.WithLock(func(st *state.Store) {
		st.Rooms[room] = &state.Room{ID: room, CanonicalAlias: "#chat:example.org", Name: "Chat"}
		st.Members[room] = []state.Member{{UserID: alice, DisplayName: "Alice", AvatarMXC: "mxc://example.org/alice", Abbr: "AL", ColorIndex: 3}}
		st.Timelines[room] = []*state.Message{{Sender: alice, SenderName: "Older"}, {Sender: bob, SenderName: "Bob"}}
		st.Timelines["!other:example.org"] = []*state.Message{{Sender: bob, SenderName: "Robert"}}
	})
	var uid *core.Signal[id.UserID]
	var user *core.Memo[resolvedUserPill]
	var target *core.Memo[resolvedRoomPill]
	var userReads, roomReads int
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(1))
		a.selectedRoom = core.NewSignal(cx, room)
		uid = core.NewSignal(cx, alice)
		user = a.userPillDisplay(cx, adwUserPillOptions{UserID: func() id.UserID {
			userReads++
			return uid.Get()
		}})
		target = a.roomPillDisplay(cx, adwRoomPillOptions{Target: func() string {
			roomReads++
			return "#CHAT:example.org"
		}})
		return core.View{}
	})
	for range 6 {
		if got := user.Get(); got.name != "Alice" || got.abbr != "AL" || got.mxc != "mxc://example.org/alice" || got.colorIdx != 3 {
			t.Fatalf("member display = %+v", got)
		}
		if got := target.Get(); got.roomID != room || got.name != "Chat" {
			t.Fatalf("alias display = %+v", got)
		}
	}
	if userReads != 1 || roomReads != 1 {
		t.Fatalf("resolutions: user=%d room=%d, want 1 each", userReads, roomReads)
	}
	a.store.WithLock(func(st *state.Store) {
		delete(st.Members, room)
		st.Rooms[room].Name = "Renamed"
	})
	a.rev.Set(2)
	if user.Get().name != "Older" || target.Get().name != "Renamed" || userReads != 2 || roomReads != 2 {
		t.Fatalf("revision: user=%+v (%d), room=%+v (%d)", user.Get(), userReads, target.Get(), roomReads)
	}
	uid.Set(bob)
	if got := user.Get(); got.userID != bob || got.name != "Bob" {
		t.Fatalf("changed user = %+v", got)
	}
	a.selectedRoom.Set("!other:example.org")
	if got := user.Get(); got.name != "Robert" || userReads != 4 || roomReads != 2 {
		t.Fatalf("changed room: user=%+v (%d), room reads=%d", got, userReads, roomReads)
	}
}
