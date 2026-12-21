// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestAddExistingRoomsToSpace(t *testing.T) {
	now := time.Now()
	app, store, driver := newInviteTestApp(t, 1100, 740, func(store *state.Store) {
		store.Rooms[testSpaceID] = &state.Room{ID: testSpaceID, Name: "Team", IsSpace: true}
		store.Rooms["!in:example.org"] = &state.Room{ID: "!in:example.org", Name: "Listed"}
		store.Rooms["!alpha:example.org"] = &state.Room{ID: "!alpha:example.org", Name: "Alpha", SortingTimestamp: now}
		store.Rooms["!beta:example.org"] = &state.Room{ID: "!beta:example.org", Name: "Beta", SortingTimestamp: now.Add(-time.Minute)}
		store.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", Name: "Friend", DMUserID: "@friend:example.org"}
		store.Rooms["!other:example.org"] = &state.Room{ID: "!other:example.org", Name: "Other Space", IsSpace: true}
		store.SpaceEdges[testSpaceID] = []id.RoomID{"!in:example.org"}
	})
	app.canEditSpaceChildrenHook = func(spaceID id.RoomID) bool { return spaceID == testSpaceID }
	var mu sync.Mutex
	var calls []id.RoomID
	release := make(chan struct{})
	app.addSpaceChildHook = func(_ context.Context, spaceID, childID id.RoomID, _ bool) error {
		mu.Lock()
		calls = append(calls, childID)
		mu.Unlock()
		if spaceID != testSpaceID {
			t.Errorf("space=%q", spaceID)
		}
		<-release
		if childID == "!beta:example.org" {
			return errors.New("refused")
		}
		return nil
	}
	callCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(calls)
	}
	app.selectSpace(testSpaceID)
	driver.Settle()
	driver.Press("id:sidebar-add")
	driver.Settle()
	driver.Press("text:Add Existing Rooms")
	driver.Settle()

	list := "id:space-add-rooms-list"
	for name, want := range map[string]int{"Alpha": 1, "Beta": 1, "Listed": 0, "Friend": 0, "Other Space": 0, "Team": 0} {
		if got := len(driver.Query(list + " >> text:" + name)); got != want {
			t.Errorf("%s listed %d times, want %d", name, got, want)
		}
	}
	alphaBounds := driver.Find(list + " >> label:Alpha").Bounds()
	driver.Press(list + " >> label:Alpha >> id:space-add-room >> text:Add")
	waitUntil(t, driver, "add request", func() bool { return callCount() == 1 })
	if len(driver.Query(list+" >> label:Alpha >> role:progressbar")) != 1 {
		t.Fatal("no progress while adding")
	}
	release <- struct{}{}
	waitUntil(t, driver, "added", func() bool { return len(driver.Query(list+" >> label:Alpha >> text:Added")) == 1 })
	if got := driver.Find(list + " >> label:Alpha").Bounds(); got != alphaBounds {
		t.Fatalf("row moved: %v → %v", alphaBounds, got)
	}

	// The space lists Alpha after sync; the row stays, marked as added.
	store.WithLock(func(store *state.Store) {
		store.SpaceEdges[testSpaceID] = append(store.SpaceEdges[testSpaceID], "!alpha:example.org")
	})
	app.NotifyStateChanged()
	driver.Settle()
	if len(driver.Query(list+" >> label:Alpha >> text:Added")) != 1 {
		t.Fatal("added row left the list after sync")
	}

	driver.Press(list + " >> label:Beta >> id:space-add-room >> text:Add")
	waitUntil(t, driver, "second request", func() bool { return callCount() == 2 })
	release <- struct{}{}
	waitUntil(t, driver, "failure toast", func() bool { return len(driver.Query("text:Could not add Beta: refused")) == 1 })
	if len(driver.Query(list+" >> label:Beta >> id:space-add-room")) != 1 {
		t.Fatal("Add not offered again after a failure")
	}

	driver.Type("id:space-add-rooms-search", "bet")
	driver.Settle()
	if len(driver.Query(list+" >> text:Alpha")) != 0 || len(driver.Query(list+" >> text:Beta")) != 1 {
		t.Fatal("search did not filter the list")
	}
	driver.Type("id:space-add-rooms-search", "zzz")
	driver.Settle()
	if len(driver.Query("text:No rooms to add")) != 1 {
		t.Fatal("empty state missing")
	}
	driver.Press("role:dialog Add Existing Rooms >> text:Close")
	driver.Settle()
	if app.spaceLinkTarget.Get().open() {
		t.Fatal("dialog still open")
	}
}

func TestAddRoomToSpaces(t *testing.T) {
	const (
		room   = id.RoomID("!room:example.org")
		listed = id.RoomID("!listed:example.org")
		locked = id.RoomID("!locked:example.org")
	)
	app, _, driver := newInviteTestApp(t, 1100, 740, func(store *state.Store) {
		store.Rooms[room] = &state.Room{ID: room, Name: "Lobby"}
		store.Rooms[testSpaceID] = &state.Room{ID: testSpaceID, Name: "Team", IsSpace: true}
		store.Rooms[listed] = &state.Room{ID: listed, Name: "Listing Space", IsSpace: true}
		store.Rooms[locked] = &state.Room{ID: locked, Name: "Locked Space", IsSpace: true}
		store.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", Name: "Friend", DMUserID: "@friend:example.org"}
		store.SpaceEdges[listed] = []id.RoomID{room}
	})
	app.canEditSpaceChildrenHook = func(spaceID id.RoomID) bool { return spaceID != locked }
	added := make(chan [2]id.RoomID, 1)
	app.addSpaceChildHook = func(_ context.Context, spaceID, childID id.RoomID, admitMembers bool) error {
		added <- [2]id.RoomID{spaceID, childID}
		if !admitMembers {
			t.Error("space members not admitted after turning it on")
		}
		return errors.Join(matrix.ErrSpaceMembersNotAdmitted, errors.New("old room"))
	}
	driver.Settle()

	driver.RightClick(`text:"Friend"`)
	driver.Settle()
	driver.Find("label:Room Details")
	driver.Press("label:Organize")
	driver.Settle()
	if driver.Exists("label:Add to Space…") {
		t.Fatal("direct chats offer Add to Space")
	}
	driver.Key("escape")
	driver.Settle()
	driver.Key("escape")
	driver.Settle()

	driver.RightClick(`text:"Lobby"`)
	driver.Settle()
	driver.Press("label:Organize")
	driver.Settle()
	driver.Press("label:Add to Space…")
	driver.Settle()
	list := "id:space-add-rooms-list"
	if len(driver.Query("role:dialog Add to Space")) == 0 {
		t.Fatal("Add to Space dialog not open")
	}
	for name, want := range map[string]int{"Team": 1, "Listing Space": 0, "Locked Space": 0, "Lobby": 0} {
		if got := len(driver.Query(list + " >> text:" + name)); got != want {
			t.Errorf("%s listed %d times, want %d", name, got, want)
		}
	}
	driver.Press("label:Let Space Members Join")
	driver.Settle()
	driver.Press(list + " >> label:Team >> id:space-add-room >> text:Add")
	if got := <-added; got != [2]id.RoomID{testSpaceID, room} {
		t.Fatalf("added %v", got)
	}
	// The room is in the space even though its members still need an invite.
	waitUntil(t, driver, "added", func() bool { return len(driver.Query(list+" >> label:Team >> text:Added")) == 1 })
	waitUntil(t, driver, "toast", func() bool {
		return len(driver.Query("text:Added Lobby, but members of Team still need an invite")) == 1
	})
}
