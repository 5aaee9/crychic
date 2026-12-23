// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestMacOSApplicationMenuSettings(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Environment(core.Environment{
		OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US",
	}))
	if len(app.Menu) != 3 || app.Menu[0].Label != "Crychic" || app.Menu[2].Role != desktop.MenuWindowMenu {
		t.Fatalf("application menu = %+v", app.Menu)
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
	for _, tc := range []struct{ language, label string }{
		{"zh-Hans", "设置…"}, {"zh-Hant", "設定…"}, {"en", "Settings…"},
	} {
		a.setLanguage(tc.language)
		app.Advance(0)
		if got := app.Menu[0].Items[2].Label; got != tc.label {
			t.Fatalf("Settings menu in %s = %q, want %q", tc.language, got, tc.label)
		}
	}
	// A downgrade must restore the framework's default menu, not let the
	// native Settings command bypass the blocking screen.
	a.SetStartupDowngrade(DowngradeInfo{CurrentVersion: "0.2.0"})
	app.Advance(0)
	if len(app.Menu) != 0 {
		t.Fatalf("custom menu remains on downgrade screen: %+v", app.Menu)
	}
}

func TestMacOSApplicationMenuUpdateCheck(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	for _, tc := range []struct {
		name         string
		checkUpdates bool
	}{{"managed", false}, {"direct", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var checked int
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				desktop.SetApplicationMenu(cx, macOSApplicationMenu(cx, tc.checkUpdates, func() {}, func() { checked++ }))
				return core.View{}
			}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"}))
			found := false
			for _, item := range app.Menu[0].Items {
				if item.Label == "Check for Updates…" {
					found = true
					app.ChooseMenu("Crychic", item.Label)
				}
			}
			wantCalls := 0
			if tc.checkUpdates {
				wantCalls = 1
			}
			if found != tc.checkUpdates || checked != wantCalls {
				t.Fatalf("checkUpdates = %v, item present = %v, calls = %d", tc.checkUpdates, found, checked)
			}
		})
	}
}

func TestApplicationMenuLeavesOtherPlatformsUnchanged(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless application menu")
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, a.Root, nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	if len(app.Menu) != 0 {
		t.Fatalf("unexpected custom menu outside macOS: %+v", app.Menu)
	}
}
