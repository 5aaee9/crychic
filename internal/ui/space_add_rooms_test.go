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
	app.addSpaceChildHook = func(_ context.Context, spaceID, childID id.RoomID) error {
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
	if app.addSpaceRoomsTarget.Get() != "" {
		t.Fatal("dialog still open")
	}
}
