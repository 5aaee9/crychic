// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/nativecomponents"
)

func stubNativeComponents(t *testing.T, probe func(string) []nativecomponents.Component) {
	t.Helper()
	saved := nativeComponentsProbe
	t.Cleanup(func() { nativeComponentsProbe = saved })
	nativeComponentsProbe = probe
}

func TestNativeComponentsRows(t *testing.T) {
	stubNativeComponents(t, func(displayServer string) []nativecomponents.Component {
		if displayServer != "wayland" {
			t.Errorf("probe display server = %q, want wayland", displayServer)
		}
		return []nativecomponents.Component{
			{ID: nativecomponents.GTKSchema, OK: true},
			{ID: nativecomponents.WaylandIM, OK: false},
		}
	})
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop, DisplayServer: "wayland",
	}))

	a.openSettingsTab("development")
	app.Settle()

	requireTexts(t, app,
		"Native Components",
		"1 native component check passed",
		"Input Method",
		"GTK_IM_MODULE should not be set on Wayland, as it may put the input method in an abnormal state.",
	)
	app.Find("id:settings-native-wayland-im")
	if app.Exists("id:settings-native-gtk-schema") {
		t.Fatal("passed component check shown while collapsed")
	}

	app.Press("id:settings-native-passed-toggle")
	app.Settle()
	requireTexts(t, app, "File Chooser", "GTK file chooser schema is loaded")
	app.Find("id:settings-native-gtk-schema")

	app.Press("id:settings-native-passed-toggle")
	app.Settle()
	if app.Exists("id:settings-native-gtk-schema") {
		t.Fatal("passed component check still shown after collapsing")
	}
}

func TestNativeComponentsPassedCount(t *testing.T) {
	stubNativeComponents(t, func(string) []nativecomponents.Component {
		return []nativecomponents.Component{
			{ID: nativecomponents.GTKSchema, OK: true},
			{ID: nativecomponents.WaylandIM, OK: true},
		}
	})
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop, DisplayServer: "x11",
	}))

	a.openSettingsTab("development")
	app.Settle()

	requireTexts(t, app, "Native Components", "2 native component checks passed")
	if app.Exists("id:settings-native-gtk-schema") {
		t.Fatal("passed component check shown while collapsed")
	}

	app.Press("id:settings-native-passed-toggle")
	app.Settle()
	requireTexts(t, app, "File Chooser", "Input Method")
	app.Find("id:settings-native-gtk-schema")
	app.Find("id:settings-native-wayland-im")
}

func TestNativeComponentsGroupHiddenWithoutChecks(t *testing.T) {
	stubNativeComponents(t, func(string) []nativecomponents.Component { return nil })
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop,
	}))

	a.openSettingsTab("development")
	app.Settle()

	if app.Exists("text:Native Components") {
		t.Fatal("Native Components group shown without any checks")
	}
	if app.Exists("id:settings-native-gtk-schema") {
		t.Fatal("native component row shown without any checks")
	}
}
