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

func TestNativeContextMenuKeyboardAndReplacement(t *testing.T) {
	var builds, actions int
	var open bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		button := core.View{TestID: "entry", OnPress: func(core.PressEvent) {}, Style: core.Style{Width: core.Pt(100), Height: core.Pt(30)}}
		return nativeContextMenu(cx, button, func() []dropdownItem {
			builds++
			return []dropdownItem{{label: func() string { return "Action" }, onSelect: func() { actions++ }}}
		}, func(v bool) { open = v })
	}, desktopEnv(core.OSWindows))
	app.Focus("id:entry")
	if builds != 0 {
		t.Fatal("context menu assembled while the row was idle")
	}
	app.Key("shift+f10")
	b := app.Find("id:entry").WindowFrame()
	if !open || len(app.PopupMenu) != 1 || app.PopupAt.Y < b.Origin.Y+b.Size.Height {
		t.Fatalf("keyboard menu at %v, want below focused row %v", app.PopupAt, b)
	}
	app.RightClick("id:entry")
	if !open || builds != 2 || actions != 0 {
		t.Fatal("replacing a menu should keep its trigger active without choosing an item")
	}
	app.ChoosePopup("Action")
	if open || actions != 1 {
		t.Fatalf("open=%t, action count=%d", open, actions)
	}
}

func TestNativeSettingsLanguageMenu(t *testing.T) {
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 1024, 740, nil)
	a.openSettingsTab("general")
	app.Settle()
	const row = "id:settings-language-select"
	app.Press(row)
	if len(app.PopupMenu) < 3 || !app.PopupMenu[1].Separator || !menuItemAt(t, app.PopupMenu, "Follow system").Checked {
		t.Fatal("expected selected system language followed by a separator")
	}
	app.ChoosePopup("简体中文")
	app.Settle()
	if app.Find(row).Props.Label != "语言" {
		t.Fatal("language row did not update in place")
	}
	app.Press(row)
	if !menuItemAt(t, app.PopupMenu, "简体中文").Checked || menuItemAt(t, app.PopupMenu, "跟随系统").Checked {
		t.Fatal("native menu lost the new selection")
	}
	app.ClosePopup()
	app.Settle()
	if a.language.Get() != "zh-Hans" {
		t.Fatal("closing the menu changed the language")
	}
}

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
