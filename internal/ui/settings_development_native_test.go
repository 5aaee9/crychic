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
			{ID: nativecomponents.Glycin, OK: false},
			{ID: nativecomponents.GTKSchema, OK: true},
			{ID: nativecomponents.GStreamer, OK: false},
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
		"Image Decoding",
		"Glycin is not loaded. Images are decoded with Go's own decoder, which may cause excessive allocation and sluggish animations.",
		"Media Playback",
		"GStreamer components are missing. Videos cannot play in previews, and calls cannot be started or answered.",
		"Input Method",
		"GTK_IM_MODULE should not be set on Wayland, as it may put the input method in an abnormal state.",
	)
	app.Find("id:settings-native-glycin")
	app.Find("id:settings-native-gstreamer")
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
			{ID: nativecomponents.Glycin, OK: true},
			{ID: nativecomponents.GTKSchema, OK: true},
			{ID: nativecomponents.GStreamer, OK: true},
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
	if app.Exists("id:settings-native-glycin") {
		t.Fatal("passed component check shown while collapsed")
	}

	app.Press("id:settings-native-passed-toggle")
	app.Settle()
	requireTexts(t, app, "Image Decoding", "File Chooser", "Media Playback")
	app.Find("id:settings-native-glycin")
	app.Find("id:settings-native-gtk-schema")
	app.Find("id:settings-native-gstreamer")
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
	if app.Exists("id:settings-native-glycin") {
		t.Fatal("native component row shown without any checks")
	}
}
