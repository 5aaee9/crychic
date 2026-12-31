// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestNativeSpaceRailMenus(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless popup menu")
	}
	rt := newRailTest(t, 2)
	app := rt.app
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"})
	app.Settle()
	app.RightClick("label:Direct Messages")
	if len(app.PopupMenu) != 1 || !menuItemAt(t, app.PopupMenu, "Mark as Read").Disabled {
		t.Fatalf("read DMs menu = %+v", app.PopupMenu)
	}
	app.ClosePopup()

	calls := make(chan id.RoomID, 1)
	rt.a.markSpaceReadFn = func(_ context.Context, sid id.RoomID) (matrix.SpaceReadResult, error) {
		calls <- sid
		return matrix.SpaceReadResult{MarkedRooms: 1}, nil
	}
	alpha := railSpaces[0].id
	setSpaceRoomUnread(rt, alpha, true)
	app.Settle()
	app.RightClick("label:Home")
	app.ChoosePopup("Mark as Read")
	waitUntil(t, app, "Home marked read", func() bool { return len(calls) == 1 })
	if got := <-calls; got != state.SpaceIDHome {
		t.Fatalf("marked %s, want Home", got)
	}

	app.RightClick("label:Alpha")
	want := []string{"Mark as Read", "Space Details", "Copy Space ID", "Report Space", "Move Down"}
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, want) || app.PopupMenu[0].Disabled {
		t.Fatalf("first space menu = %+v", app.PopupMenu)
	}
	app.ChoosePopup("Move Down")
	app.Settle()
	rt.wantMoves(railMove{alpha, 1})
	rt.wantOrder("Beta", "Alpha")
	app.RightClick("label:Alpha")
	want[len(want)-1] = "Move Up"
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, want) {
		t.Fatalf("last space menu = %q", got)
	}
	app.ChoosePopup("Copy Space ID")
	if app.Clipboard != string(alpha) {
		t.Fatalf("copied %q, want %s", app.Clipboard, alpha)
	}
}
