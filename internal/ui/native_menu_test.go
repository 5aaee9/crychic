// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func TestSidebarSortMenu(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless platform menus")
	}
	for _, tc := range []struct {
		os        core.OS
		simulated bool
		native    bool
	}{
		{core.OSMacOS, false, true},
		{core.OSWindows, false, true},
		{core.OSAndroid, false, true},
		{core.OSIOS, false, true},
		{core.OSLinux, false, false},
		{core.OSWeb, false, false},
		{core.OSAndroid, true, false},
	} {
		name := string(tc.os)
		if tc.simulated {
			name += "-simulated"
		}
		t.Run(name, func(t *testing.T) {
			env := core.Environment{OS: tc.os, Locale: "en-US", Simulated: tc.simulated}
			a, app := newMobileFullScreenTestApp(t, env, 1100, 740, nil)
			const trigger = "id:sidebar-view"
			if b := app.Find(trigger); b.Props.Role != core.RoleButton || b.Props.Label != "Sort" {
				t.Fatalf("sort trigger = %v %q", b.Props.Role, b.Props.Label)
			}
			app.Press(trigger)
			if tc.native {
				want := []string{"Sort by activity", "Unread first", "Sort by name", "Space order"}
				if got := menuLabels(app.PopupMenu); !slices.Equal(got, want) {
					t.Fatalf("sort options = %q, want %q", got, want)
				}
				for i, item := range app.PopupMenu {
					if !item.Radio || !item.Checkable || item.Checked != (i == 0) {
						t.Fatalf("sort option %d = %+v", i, item)
					}
				}
				app.ChoosePopup("Sort by name")
			} else {
				if len(app.PopupMenu) != 0 || !app.Find("role:menuitemradio Sort by activity").Props.Checked {
					t.Fatal("expected the Adw menu with activity selected")
				}
				app.Press("role:menuitemradio Sort by name")
			}
			app.Advance(motionPopover)
			if got := a.accountPrefs().Get().RoomSort; got != config.RoomSortName {
				t.Fatalf("room sort = %q, want name", got)
			}
			a.setLanguage("zh-Hans")
			app.Settle()
			if got := app.Find(trigger).Props.Label; got != "排序" {
				t.Fatalf("translated trigger = %q", got)
			}
			app.Press(trigger)
			if tc.native {
				if !menuItemAt(t, app.PopupMenu, "按名称排序").Checked || menuItemAt(t, app.PopupMenu, "按最近活跃排序").Checked {
					t.Fatalf("updated sort menu = %+v", app.PopupMenu)
				}
			} else if !app.Find("role:menuitemradio 按名称排序").Props.Checked {
				t.Fatal("Adw menu lost the sort selection")
			}
		})
	}
}

func TestSidebarNativeSpaceMenu(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless popup menu")
	}
	a, _, app := newSpaceCreateTestApp(t, true)
	app.SetEnvironment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, Locale: "en-US"})
	const trigger = "id:sidebar-add"
	b := app.Find(trigger)
	if b.Props.Role != core.RoleButton || b.Props.Label != "Add to space" || len(b.Menu) != 4 || !b.Menu[2].Separator {
		t.Fatalf("add trigger = %v %q, menu = %+v", b.Props.Role, b.Props.Label, b.Menu)
	}
	for _, label := range []string{"New Room", "New Subspace", "Add Existing Rooms"} {
		item := menuItemAt(t, b.Menu, label)
		if item.Icon.SVG == nil || item.Checkable || !item.HasHandler {
			t.Fatalf("space action = %+v", item)
		}
	}
	app.Press(trigger)
	app.ChoosePopup("New Subspace")
	app.Settle()
	if a.createRoom == nil || a.createRoom.target.Get() != (createRoomTarget{Space: true, Parent: testSpaceID}) {
		t.Fatal("New Subspace did not target the selected space")
	}
}
