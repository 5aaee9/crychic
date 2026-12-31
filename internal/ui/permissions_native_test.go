// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestNativePermissionChoices(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless popup menus")
	}
	const room = id.RoomID("!permissions:example.org")
	env := core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 1100, 900, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "Room"}
	})
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			return matrix.RoomPowerLevelsSnapshot{
				CanEdit: true, OwnPowerLevel: 50, Ban: 100, EventsDefault: 10,
				Users: map[id.UserID]int{"@bob:example.org": 0},
			}
		},
	}
	a.showRoomDetails(a.rootCx, room, detailsPagePermissions, &matrix.RoomDetails{ID: room, Name: "Room"})
	app.Settle()
	const field = "id:perm-invite"
	const presets = "id:presets-perm-invite"
	const save = "id:perm-save-btn"
	if app.Exists("id:presets-perm-ban") || app.Exists("id:perm-ban") || !app.Find(save).Props.Disabled {
		t.Fatal("higher power level or unchanged draft is editable")
	}
	inputID := app.Find(field).ID
	app.Press(presets)
	member := locales.DetailsRoleMember(a.rootCx) + " (0)"
	mod := locales.DetailsRoleModerator(a.rootCx) + " (50)"
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, []string{member, mod}) {
		t.Fatalf("presets for moderator = %q", got)
	}
	if item := menuItemAt(t, app.PopupMenu, member); !item.Radio || !item.Checked {
		t.Fatalf("initial member preset = %+v", item)
	}
	app.ChoosePopup(mod)
	app.Settle()
	if v := app.Find(field); v.ID != inputID || v.Text != "50" || app.Find(save).Props.Disabled {
		t.Fatalf("preset left editor %v at %q or save disabled", v.ID, v.Text)
	}
	app.Clear(field)
	app.Type(field, "17")
	app.Press(presets)
	if menuItemAt(t, app.PopupMenu, member).Checked || menuItemAt(t, app.PopupMenu, mod).Checked {
		t.Fatal("custom level matched a preset")
	}
	app.ClosePopup()
	app.Press("id:presets-perm-user-@bob:example.org")
	app.ChoosePopup(locales.RoleMuted(a.rootCx))
	app.Settle()
	if got := app.Find("id:perm-user-@bob:example.org").Text; got != "9" {
		t.Fatalf("muted power = %q, want 9", got)
	}
	const common = "id:perm-common-events"
	app.Press(common)
	message := locales.PermEventMessage(a.rootCx)
	app.ChoosePopup(message)
	app.Settle()
	if got := app.Find("id:perm-event-" + event.EventMessage.Type).Text; got != "10" {
		t.Fatalf("message level = %q, want 10", got)
	}
	app.Press(common)
	if slices.Contains(menuLabels(app.PopupMenu), message) {
		t.Fatal("common event offered an existing override")
	}
	app.ClosePopup()
	app.Press("id:perm-discard-btn")
	app.Settle()
	if app.Find(field).Text != "0" || app.Exists("id:perm-event-"+event.EventMessage.Type) || !app.Find(save).Props.Disabled {
		t.Fatal("discard did not reset the permission draft")
	}
}
