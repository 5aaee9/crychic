// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

func menuLabels(items []nsgotest.MenuItem) []string {
	var labels []string
	for _, it := range items {
		if !it.Separator {
			labels = append(labels, it.Label)
		}
	}
	return labels
}

func menuItemAt(t *testing.T, items []nsgotest.MenuItem, path ...string) nsgotest.MenuItem {
	t.Helper()
	for i, label := range path {
		k := slices.IndexFunc(items, func(it nsgotest.MenuItem) bool { return it.Label == label })
		if k < 0 {
			t.Fatalf("no menu item %q in %q", path[:i+1], menuLabels(items))
		}
		if i == len(path)-1 {
			return items[k]
		}
		items = items[k].Items
	}
	t.Fatal("empty menu path")
	return nsgotest.MenuItem{}
}

func desktopEnv(os core.OS) nsgotest.Option {
	return nsgotest.Environment(core.Environment{OS: os, Idiom: core.IdiomDesktop, Locale: "en-US"})
}

func TestMacOSApplicationMenuSettings(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), desktopEnv(core.OSMacOS))
	want := []string{"Crychic", "File", "Edit", "View", "Room", "Account", "Window", "Help"}
	if got := menuLabels(app.Menu); !slices.Equal(got, want) {
		t.Fatalf("menu bar = %q, want %q", got, want)
	}
	if app.Menu[6].Role != desktop.MenuWindowMenu || app.Menu[7].Role != desktop.MenuHelpMenu {
		t.Fatalf("Window and Help roles = %v, %v", app.Menu[6].Role, app.Menu[7].Role)
	}
	items := app.Menu[0].Items
	if len(items) < 4 || items[0].Role != desktop.MenuAbout || !items[1].Separator || items[len(items)-1].Role != desktop.MenuQuit {
		t.Fatalf("app menu items = %+v", items)
	}
	if item := items[2]; item.Label != "Settings…" || item.Shortcut != "mod+," || item.NotInText || !item.HasHandler {
		t.Fatalf("Settings item = %+v", item)
	}
	app.ChooseMenu("Crychic", "Settings…")
	if !a.settingsOpen.GetUntracked() {
		t.Fatal("Settings menu did not open settings")
	}
	a.openSettingsTab("interface")
	app.Key("mod+,")
	if a.settingsTab.GetUntracked() != "interface" {
		t.Fatal("Settings shortcut reset an already open settings page")
	}
	a.settingsOpen.Set(false)
	app.Advance(0)
	app.Key("mod+,")
	if !a.settingsOpen.GetUntracked() || a.settingsTab.GetUntracked() != "general" {
		t.Fatal("Settings shortcut did not open the default settings page")
	}
	for _, tc := range []struct{ language, settings, file string }{
		{"zh-Hans", "设置…", "文件"}, {"zh-Hant", "設定…", "檔案"}, {"ja", "設定…", "ファイル"}, {"en", "Settings…", "File"},
	} {
		a.setLanguage(tc.language)
		app.Advance(0)
		if got := app.Menu[0].Items[2].Label; got != tc.settings {
			t.Fatalf("Settings menu in %s = %q, want %q", tc.language, got, tc.settings)
		}
		if got := app.Menu[1].Label; got != tc.file {
			t.Fatalf("File menu in %s = %q, want %q", tc.language, got, tc.file)
		}
	}
	if item := menuItemAt(t, app.Menu, "File", "New Room…"); !item.Disabled {
		t.Fatal("New Room is enabled without a signed-in account")
	}
	// A downgrade must restore the framework's default menu, not let the
	// native Settings command bypass the blocking screen.
	a.SetStartupDowngrade(DowngradeInfo{CurrentVersion: "0.2.0"})
	app.Advance(0)
	if len(app.Menu) != 0 || len(app.DockMenu) != 0 {
		t.Fatalf("custom menus remain on downgrade screen: %+v %+v", app.Menu, app.DockMenu)
	}
}

func TestApplicationMenuOnWindowsAndLinux(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	for name, os := range map[string]core.OS{"windows": core.OSWindows, "linux": core.OSLinux} {
		t.Run(name, func(t *testing.T) {
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
			app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), desktopEnv(os))
			want := []string{"File", "Edit", "View", "Room", "Account", "Help"}
			if got := menuLabels(app.Menu); !slices.Equal(got, want) {
				t.Fatalf("menu bar = %q, want %q", got, want)
			}
			file := app.Menu[0].Items
			if file[len(file)-1].Role != desktop.MenuQuit {
				t.Fatalf("File menu does not end with Quit: %+v", file)
			}
			if item := menuItemAt(t, app.Menu, "File", "Settings…"); item.Shortcut != "mod+," {
				t.Fatalf("Settings item = %+v", item)
			}
			app.ChooseMenu("Help", "About Crychic")
			if !a.settingsOpen.GetUntracked() || a.settingsTab.GetUntracked() != "about" {
				t.Fatal("About did not open the About settings page")
			}
			hasNotify := slices.Contains(menuLabels(app.DockMenu), "Show Notifications")
			if hasNotify != (os != core.OSWindows) {
				t.Fatalf("Dock menu %q: notifications switch present = %v", menuLabels(app.DockMenu), hasNotify)
			}
		})
	}
}

func TestApplicationMenuRoomActions(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	const rid = "!pub:example.org"
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", CanonicalAlias: "#general:example.org"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), desktopEnv(core.OSMacOS))
	app.Advance(0)

	for _, label := range []string{"Mark as Unread", "Members", "Room Details", "Copy Address", "Leave Room"} {
		if item := menuItemAt(t, app.Menu, "Room", label); item.Disabled || !item.HasHandler {
			t.Fatalf("Room menu item %q = %+v", label, item)
		}
	}
	if item := menuItemAt(t, app.Menu, "Room", "Notifications", "Default"); !item.Radio || !item.Checked {
		t.Fatalf("default notification level item = %+v", item)
	}
	app.ChooseMenu("Room", "Copy Room ID")
	if app.Clipboard != rid {
		t.Fatalf("clipboard = %q, want the room ID", app.Clipboard)
	}
	app.ChooseMenu("Room", "Leave Room")
	if got, ok := modalPayload[id.RoomID](a, "leave-room"); !ok || got != rid {
		t.Fatal("Leave Room did not ask to leave the open room")
	}
	a.dismissModal("leave-room")
	app.ChooseMenu("File", "New Room…")
	if !a.hasModal("create-room") {
		t.Fatal("New Room did not open the create room dialog")
	}
	a.dismissModal("create-room")
	app.Advance(0)

	// The palette's own key binding runs before the menu item that shows
	// the same shortcut, so the key opens the palette once.
	app.Key("mod+k")
	if !a.globalSearchOpen.GetUntracked() {
		t.Fatal("the Search shortcut did not open the palette")
	}
	a.globalSearchOpen.Set(false)

	a.selectedRoom.Set("")
	app.Advance(0)
	for _, path := range [][]string{{"Room", "Leave Room"}, {"Room", "Members"}, {"Edit", "Search This Room…"}} {
		if item := menuItemAt(t, app.Menu, path...); !item.Disabled {
			t.Fatalf("%q is enabled with no room open", path)
		}
	}
}

func TestApplicationMenuSwitchesAccounts(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	_, mgr, alice, bob, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{}, desktopEnv(core.OSLinux))
	check := func(active string) {
		t.Helper()
		accounts := menuItemAt(t, app.Menu, "Account").Items
		for i, want := range []struct{ label, user, shortcut string }{
			{"Alice", "@alice:example.org", "mod+1"}, {"Bob", "@bob:example.org", "mod+2"},
		} {
			it := accounts[i]
			if it.Label != want.label || it.Subtitle != want.user || it.Shortcut != want.shortcut || !it.Radio || it.Checked != (want.label == active) {
				t.Fatalf("account item %d = %+v, active %s", i, it, active)
			}
		}
	}
	check("Alice")
	app.ChooseMenu("Account", "Bob")
	app.Settle()
	if mgr.ActiveAccountID() != bob.ID {
		t.Fatal("choosing Bob did not switch to his account")
	}
	check("Bob")
	app.Key("mod+1")
	app.Settle()
	if mgr.ActiveAccountID() != alice.ID {
		t.Fatal("the first account's shortcut did not switch back")
	}
	check("Alice")
	if !slices.Contains(menuLabels(menuItemAt(t, app.Menu, "Account").Items), "Add Account…") {
		t.Fatal("Account menu has no Add Account item")
	}
}

func TestDockMenuOpensSettings(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), desktopEnv(core.OSMacOS))
	if item := menuItemAt(t, app.DockMenu, "Show Notifications"); !item.Checkable {
		t.Fatalf("Dock notifications item = %+v", item)
	}
	app.ChooseDockMenu("Settings…")
	if !a.settingsOpen.GetUntracked() {
		t.Fatal("the Dock menu's Settings did not open settings")
	}
}
