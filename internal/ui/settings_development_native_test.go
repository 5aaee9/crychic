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

func stubNativeComponents(t *testing.T, voice bool, probe func(string) []nativecomponents.Component) {
	t.Helper()
	savedProbe, savedVoice := nativeComponentsProbe, voiceSupported
	t.Cleanup(func() { nativeComponentsProbe, voiceSupported = savedProbe, savedVoice })
	nativeComponentsProbe = probe
	voiceSupported = func(*core.Scope) bool { return voice }
}

func TestNativeComponentsRows(t *testing.T) {
	stubNativeComponents(t, false, func(displayServer string) []nativecomponents.Component {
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
		"Calls",
		"Voice input and output are unavailable, so calls cannot be started or answered.",
	)
	app.Find("id:settings-native-wayland-im")
	app.Find("id:settings-native-calls")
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
	stubNativeComponents(t, true, func(string) []nativecomponents.Component {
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

	requireTexts(t, app, "Native Components", "3 native component checks passed")
	if app.Exists("id:settings-native-gtk-schema") {
		t.Fatal("passed component check shown while collapsed")
	}

	app.Press("id:settings-native-passed-toggle")
	app.Settle()
	requireTexts(t, app, "File Chooser", "Input Method", "Calls", "Voice input and output are available")
	app.Find("id:settings-native-gtk-schema")
	app.Find("id:settings-native-wayland-im")
	app.Find("id:settings-native-calls")
}

func TestNativeComponentsGroupShowsCallsWithoutPlatformChecks(t *testing.T) {
	stubNativeComponents(t, false, func(string) []nativecomponents.Component { return nil })
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop,
	}))

	a.openSettingsTab("development")
	app.Settle()

	requireTexts(t, app, "Native Components", "Calls")
	app.Find("id:settings-native-calls")
	if app.Exists("id:settings-native-gtk-schema") || app.Exists("id:settings-native-passed-toggle") {
		t.Fatal("platform component rows shown without platform checks")
	}
}
