// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestCreateSpaceFromRail(t *testing.T) {
	for _, width := range []int{390, 1100} {
		t.Run(map[int]string{390: "compact", 1100: "desktop"}[width], func(t *testing.T) {
			app, store, driver := newInviteTestApp(t, width, 740, func(store *state.Store) {
				store.Rooms["!old:example.org"] = &state.Room{ID: "!old:example.org", Name: "Existing"}
			})
			requests := make(chan matrix.CreateRoomOptions, 1)
			app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
				requests <- options
				return "!space:example.org", nil
			}
			driver.Settle()
			// Home is selected (Selection background) and DMs is unselected (subtle Hover background).
			if got := driver.Find("label:Home").Style.Background; got != app.roles().Selection {
				t.Fatalf("selected Home background = %v, want %v", got, app.roles().Selection)
			}
			if got := driver.Find("label:Direct Messages").Style.Background; got != app.roles().Hover {
				t.Fatalf("unselected DMs background = %v, want %v", got, app.roles().Hover)
			}
			if got := driver.Find("id:space-rail-join").Style.Background; got != core.Transparent {
				t.Fatalf("space-rail-join background = %v, want transparent", got)
			}
			driver.Press("id:space-rail-create")
			driver.Settle()
			if n := len(driver.Query("role:dialog New Space >> role:switch")); n != 1 {
				t.Fatalf("space form has %d switches, want only Anyone Can Join", n)
			}
			driver.Press("id:create-room-submit")
			if len(driver.Query("text:Enter a space name.")) != 1 {
				t.Fatal("missing name validation")
			}
			driver.Type("role:dialog New Space >> role:textbox >> nth=0", "Team")
			driver.Press("role:dialog New Space >> role:switch")
			driver.Press("id:create-room-submit")
			waitUntil(t, driver, "create request", func() bool { return len(requests) == 1 })
			if options := <-requests; options != (matrix.CreateRoomOptions{Name: "Team", Public: true, Space: true}) {
				t.Fatalf("options=%+v", options)
			}
			waitUntil(t, driver, "sync wait", func() bool { return len(driver.Query("text:Space created. Waiting for it to sync…")) == 1 })

			// A New Room request while the space waits to open shows the space.
			driver.Press("role:dialog New Space >> text:Close")
			driver.Settle()
			app.openCreateRoom(createRoomTarget{})
			driver.Settle()
			if len(driver.Query("role:dialog New Room")) != 0 || len(driver.Query("text:Space created. Waiting for it to sync…")) != 1 {
				t.Fatal("pending space creation was replaced")
			}

			store.WithLock(func(store *state.Store) {
				store.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", Name: "Team", IsSpace: true}
				store.RebuildSpacesLocked()
			})
			app.NotifyStateChanged()
			driver.Settle()
			if len(driver.Query("text:Space created.")) != 1 {
				t.Fatal("created state missing")
			}
			driver.Press("id:create-room-submit")
			driver.Settle()
			if app.selectedSpace.Get() != "!space:example.org" || app.createRoomOpen.Get() {
				t.Fatalf("open space selected %q, dialog open %v", app.selectedSpace.Get(), app.createRoomOpen.Get())
			}

			// The next New Room starts from an empty room form.
			app.openCreateRoom(createRoomTarget{})
			driver.Settle()
			if len(driver.Query("role:dialog New Room >> role:switch")) != 2 {
				t.Fatal("room form missing after the space opened")
			}
		})
	}
}

const (
	testSpaceID = id.RoomID("!team:example.org")
	testRoomID  = id.RoomID("!new:example.org")
)

func newSpaceCreateTestApp(t *testing.T, canAdd bool) (*App, *state.Store, *nsgotest.App) {
	t.Helper()
	app, store, driver := newInviteTestApp(t, 1100, 740, func(store *state.Store) {
		store.Rooms["!old:example.org"] = &state.Room{ID: "!old:example.org", Name: "Existing"}
		store.Rooms[testSpaceID] = &state.Room{ID: testSpaceID, Name: "Team", IsSpace: true}
	})
	app.canEditSpaceChildrenHook = func(spaceID id.RoomID) bool { return canAdd && spaceID == testSpaceID }
	app.postToRoot(func(*core.Scope) { app.selectSpace(testSpaceID) })
	driver.Settle()
	return app, store, driver
}

func syncCreatedChild(app *App, store *state.Store, child *state.Room) {
	store.WithLock(func(store *state.Store) {
		store.Rooms[child.ID] = child
		store.SpaceEdges[testSpaceID] = append(store.SpaceEdges[testSpaceID], child.ID)
		store.RebuildSpacesLocked()
	})
	app.NotifyStateChanged()
}

func TestCreateRoomInSpace(t *testing.T) {
	app, store, driver := newSpaceCreateTestApp(t, true)
	requests := make(chan matrix.CreateRoomOptions, 1)
	app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
		requests <- options
		return testRoomID, nil
	}
	driver.Press("id:sidebar-add")
	driver.Settle()
	driver.Press("text:New Room")
	driver.Settle()
	// The space row and the access subtitle both name the space.
	if len(driver.Query("role:dialog New Room >> text:Team")) != 2 || len(driver.Query("role:dialog New Room >> text:Members of Team can join")) != 1 {
		t.Fatalf("space row %d, member access %d", len(driver.Query("role:dialog New Room >> text:Team")), len(driver.Query("text:Members of Team can join")))
	}
	driver.Type("role:dialog New Room >> role:textbox >> nth=0", "General")
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "create request", func() bool { return len(requests) == 1 })
	if options := <-requests; options != (matrix.CreateRoomOptions{Name: "General", Encrypted: true, Parent: testSpaceID}) {
		t.Fatalf("options=%+v", options)
	}
	waitUntil(t, driver, "sync wait", func() bool { return len(driver.Query("text:Room created. Waiting for it to sync…")) == 1 })
	syncCreatedChild(app, store, &state.Room{ID: testRoomID, Name: "General"})
	driver.Settle()
	driver.Press("id:create-room-submit")
	driver.Settle()
	if app.selectedSpace.Get() != testSpaceID || app.selectedRoom.Get() != testRoomID {
		t.Fatalf("space=%q room=%q", app.selectedSpace.Get(), app.selectedRoom.Get())
	}
}

func TestCreateSubspace(t *testing.T) {
	app, store, driver := newSpaceCreateTestApp(t, true)
	requests := make(chan matrix.CreateRoomOptions, 1)
	app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
		requests <- options
		return "!sub:example.org", nil
	}
	driver.Press("id:sidebar-add")
	driver.Settle()
	driver.Press("text:New Subspace")
	driver.Settle()
	driver.Type("role:dialog New Space >> role:textbox >> nth=0", "Design")
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "create request", func() bool { return len(requests) == 1 })
	if options := <-requests; options != (matrix.CreateRoomOptions{Name: "Design", Space: true, Parent: testSpaceID}) {
		t.Fatalf("options=%+v", options)
	}
	waitUntil(t, driver, "response", func() bool { return len(driver.Query("text:Space created. Waiting for it to sync…")) == 1 })
	syncCreatedChild(app, store, &state.Room{ID: "!sub:example.org", Name: "Design", IsSpace: true})
	driver.Settle()
	driver.Press("id:create-room-submit")
	driver.Settle()
	if app.selectedSpace.Get() != testSpaceID || app.detailsRoom.Get() != "!sub:example.org" {
		t.Fatalf("space=%q details=%q", app.selectedSpace.Get(), app.detailsRoom.Get())
	}
}

func TestCreateRoomNotAddedToSpace(t *testing.T) {
	app, store, driver := newSpaceCreateTestApp(t, true)
	app.createRoomHook = func(context.Context, matrix.CreateRoomOptions) (id.RoomID, error) {
		return testRoomID, errors.Join(matrix.ErrAddToSpaceFailed, errors.New("refused"))
	}
	driver.Press("id:sidebar-add")
	driver.Settle()
	driver.Press("text:New Room")
	driver.Settle()
	driver.Type("role:dialog New Room >> role:textbox >> nth=0", "General")
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "error", func() bool {
		return len(driver.Query("text:Created, but could not add it to Team: refused")) == 1
	})
	store.WithLock(func(store *state.Store) {
		store.Rooms[testRoomID] = &state.Room{ID: testRoomID, Name: "General"}
		store.RebuildSpacesLocked()
	})
	app.NotifyStateChanged()
	driver.Settle()
	driver.Press("id:create-room-submit")
	driver.Settle()
	if app.selectedSpace.Get() != state.SpaceIDHome || app.selectedRoom.Get() != testRoomID {
		t.Fatalf("space=%q room=%q", app.selectedSpace.Get(), app.selectedRoom.Get())
	}
}

func TestCreateRoomInSpaceWithoutPermission(t *testing.T) {
	app, _, driver := newSpaceCreateTestApp(t, false)
	requests := make(chan matrix.CreateRoomOptions, 1)
	app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
		requests <- options
		return testRoomID, nil
	}
	if len(driver.Query("id:sidebar-add")) != 0 {
		t.Fatal("space menu shown without permission")
	}
	driver.Press("label:New Room")
	driver.Settle()
	if len(driver.Query("role:dialog New Room >> text:Team")) != 0 {
		t.Fatal("space row shown without permission")
	}
	driver.Type("role:dialog New Room >> role:textbox >> nth=0", "General")
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "create request", func() bool { return len(requests) == 1 })
	if options := <-requests; options.Parent != "" {
		t.Fatalf("options=%+v", options)
	}
}
