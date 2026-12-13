// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"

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
			driver.Press("id:space-rail-add")
			driver.Settle()
			driver.Press("text:New Space")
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
