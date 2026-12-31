// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestNativeGlobalSearchFooterChoices(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless popup menus")
	}
	const room = id.RoomID("!general:example.org")
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 1100, 740, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "General"}
	})
	a.openRoomMessageSearch(room)
	app.Settle()
	const sort = "id:global-search-sort-select"
	const source = "id:global-search-source-select"
	if app.Exists(sort) {
		t.Fatal("empty query offered message sorting")
	}
	app.Type("id:global-search-input", "deploy")
	app.Settle()
	app.Press(sort)
	if first := menuItemAt(t, app.PopupMenu, "Newest"); !first.Radio || !first.Checked || menuItemAt(t, app.PopupMenu, "Most relevant").Checked {
		t.Fatalf("initial order = %+v", app.PopupMenu)
	}
	app.ChoosePopup("Most relevant")
	app.Settle()
	app.Find(sort + " >> text:Most relevant")
	app.Key("x")
	if got := app.Find("id:global-search-input").Text; got != "deployx" {
		t.Fatalf("query after sorting and typing = %q", got)
	}
	app.Press(source)
	if server := menuItemAt(t, app.PopupMenu, "Server"); !server.Radio || !server.Checked {
		t.Fatalf("initial source = %+v", app.PopupMenu)
	}
	app.ChoosePopup("Local")
	app.Settle()
	if got := a.accountPrefs().PublicRoomSearchOverride(string(room)); got != config.RoomSearchLocal {
		t.Fatalf("room search override = %q, want local", got)
	}
	app.Press(source)
	if !menuItemAt(t, app.PopupMenu, "Local").Checked || menuItemAt(t, app.PopupMenu, "Server").Checked {
		t.Fatalf("updated source = %+v", app.PopupMenu)
	}
	app.ClosePopup()
}
