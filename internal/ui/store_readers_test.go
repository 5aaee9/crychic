// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestStoreReaderDomains(t *testing.T) {
	a := &App{}
	domains := []struct {
		name string
		rev  **core.Signal[uint64]
		with func(*App, func(*state.Store))
		read func(*App, func(*state.Store) bool) bool
	}{
		{"RoomList", &a.roomListRev, withRoomListStore, readRoomList[bool]},
		{"ActiveTimeline", &a.activeRoomTimelineRev, withActiveTimelineStore, readActiveTimeline[bool]},
		{"Account", &a.accountStateRev, withAccountStore, readAccount[bool]},
		{"Members", &a.membersRev, withMembersStore, readMembers[bool]},
		{"Presence", &a.presenceRev, withPresenceStore, readPresence[bool]},
		{"Calls", &a.callsRev, withCallsStore, readCalls[bool]},
		{"Threads", &a.threadsRev, withThreadsStore, readThreads[bool]},
		{"Invites", &a.invitesRev, withInvitesStore, readInvites[bool]},
		{"Scheduled", &a.scheduledRev, withScheduledStore, readScheduled[bool]},
	}
	var withHits, readHits []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(0))
		a.serviceRev = core.NewSignal(cx, uint64(0))
		for _, domain := range domains {
			*domain.rev = core.NewSignal(cx, uint64(0))
		}
		for _, domain := range domains {
			cx.Effect(func() {
				domain.with(a, func(st *state.Store) {
					if st != a.store {
						t.Errorf("%s read a different store", domain.name)
					}
					withHits = append(withHits, domain.name)
				})
			})
			cx.Effect(func() {
				got := domain.read(a, func(st *state.Store) bool {
					readHits = append(readHits, domain.name)
					return st == a.store
				})
				if got != (a.store != nil) {
					t.Errorf("%s read = %t, store present = %t", domain.name, got, a.store != nil)
				}
			})
		}
		return core.View{}
	})
	ui.Settle()
	if len(withHits)+len(readHits) != 0 {
		t.Fatalf("nil store invoked callbacks: with=%v read=%v", withHits, readHits)
	}

	a.store = state.NewStore()
	a.rev.Set(1)
	a.serviceRev.Set(1)
	ui.Settle()
	if len(withHits)+len(readHits) != 0 {
		t.Fatalf("global or service change woke store readers: with=%v read=%v", withHits, readHits)
	}
	for _, domain := range domains {
		(*domain.rev).Set(1)
		ui.Settle()
		want := []string{domain.name}
		if !slices.Equal(withHits, want) || !slices.Equal(readHits, want) {
			t.Fatalf("%s change: with=%v read=%v", domain.name, withHits, readHits)
		}
		withHits, readHits = nil, nil
	}
}

func TestStoreRoomReaders(t *testing.T) {
	const roomID = id.RoomID("!lobby:example.org")
	a := &App{}
	name := func(room *state.Room) string { return room.Name }
	var joined, timeline string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.roomListRev = core.NewSignal(cx, uint64(0))
		a.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
		cx.Effect(func() { joined = readRoom(a, roomID, name) })
		cx.Effect(func() { timeline = readTimelineRoom(a, roomID, name) })
		return core.View{}
	})
	ui.Settle()
	a.store = state.NewStore()
	a.store.Rooms[roomID] = &state.Room{ID: roomID, Name: "Lobby"}
	a.activeRoomTimelineRev.Set(1)
	ui.Settle()
	if joined != "" || timeline != "" {
		t.Fatalf("timeline change woke room metadata readers: %q, %q", joined, timeline)
	}
	a.roomListRev.Set(1)
	ui.Settle()
	if joined != "Lobby" || timeline != "Lobby" {
		t.Fatalf("joined room: %q, %q", joined, timeline)
	}
	a.store.WithDomainLock(state.DomainRoomList, func(st *state.Store) {
		delete(st.Rooms, roomID)
		st.LeftRooms[roomID] = &state.LeftRoom{Room: state.Room{ID: roomID, Name: "Archive"}}
	})
	a.roomListRev.Set(2)
	ui.Settle()
	if joined != "" || timeline != "Archive" {
		t.Fatalf("left room: %q, %q", joined, timeline)
	}
	if got := readTimelineRoom(a, "!missing:example.org", name); got != "" {
		t.Fatalf("missing room = %q", got)
	}
}
