// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/assets"
	"crychic/internal/config"
	"crychic/internal/state"
)

func startTrayApp(t *testing.T, permission core.NotificationPermission) (*App, *nsgotest.App) {
	t.Helper()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Lifecycle: core.LifecycleActive}
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		nsgo.SetMainView(cx, a.Root)
		a.InstallTray(cx)
	}, nsgotest.Size(800, 600), nsgotest.Environment(env))
	// The user changes the permission in the system's settings, then comes back.
	app.NotificationPermission = permission
	env.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(env)
	env.Lifecycle = core.LifecycleActive
	app.SetEnvironment(env)
	return a, app
}

func trayNotificationsItem(t *testing.T, app *nsgotest.App) nsgotest.MenuItem {
	t.Helper()
	app.ClickTrayIndex(0, core.MouseButtonRight)
	for _, item := range app.PopupMenu {
		if item.Label == "Show Notifications" {
			return item
		}
	}
	t.Fatalf("tray menu has no Show Notifications item: %+v", app.PopupMenu)
	return nsgotest.MenuItem{}
}

func TestTrayTogglesNotifications(t *testing.T) {
	a, app := startTrayApp(t, core.NotificationsGranted)

	if item := trayNotificationsItem(t, app); !item.Checkable || !item.Checked || item.Disabled {
		t.Fatalf("item = %+v, want checked and enabled", item)
	}
	app.ChoosePopup("Show Notifications")
	app.Settle()
	if a.accountPrefs().Get().Notifications.Enabled {
		t.Fatal("notifications still enabled after unchecking")
	}

	if item := trayNotificationsItem(t, app); item.Checked {
		t.Fatalf("item = %+v, want unchecked", item)
	}
	app.ChoosePopup("Show Notifications")
	app.Settle()
	if !a.accountPrefs().Get().Notifications.Enabled {
		t.Fatal("notifications still disabled after checking")
	}
}

func TestTrayNotificationsDisabledWhenUnavailable(t *testing.T) {
	_, app := startTrayApp(t, core.NotificationsUnavailable)

	if item := trayNotificationsItem(t, app); !item.Disabled || item.Checked {
		t.Fatalf("item = %+v, want disabled and unchecked", item)
	}
}

func TestTrayIconByOS(t *testing.T) {
	tests := []struct {
		name         string
		os           core.OS
		wantIcon     []byte
		wantTemplate bool
	}{
		{name: "linux uses monochrome tray view", os: core.OSLinux, wantIcon: nil, wantTemplate: false},
		{name: "macos uses template png", os: core.OSMacOS, wantIcon: assets.TrayTemplateIcon, wantTemplate: true},
		{name: "windows uses color png", os: core.OSWindows, wantIcon: assets.TrayIcon, wantTemplate: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
			env := core.Environment{OS: tc.os, Idiom: core.IdiomDesktop, Lifecycle: core.LifecycleActive}
			app := nsgotest.StartApp(t, func(cx *core.Scope) {
				nsgo.SetMainView(cx, a.Root)
				a.InstallTray(cx)
			}, nsgotest.Size(800, 600), nsgotest.Environment(env))

			trays := app.Trays()
			if len(trays) != 1 {
				t.Fatalf("len(Trays) = %d, want 1", len(trays))
			}
			if !bytes.Equal(trays[0].Icon, tc.wantIcon) {
				t.Fatalf("tray icon len = %d, want len %d", len(trays[0].Icon), len(tc.wantIcon))
			}
			if trays[0].Template != tc.wantTemplate {
				t.Fatalf("tray template = %v, want %v", trays[0].Template, tc.wantTemplate)
			}
		})
	}
}

func TestTraySymbolRasterizesCurrentColor(t *testing.T) {
	svg := assets.TraySymbol()
	for _, tc := range []struct {
		name  string
		color core.Color
		wantR uint8
	}{
		{name: "black", color: core.RGB(0x000000), wantR: 0x00},
		{name: "white", color: core.RGB(0xffffff), wantR: 0xff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, err := core.RasterizeSVG(svg, 32, 32, tc.color)
			if err != nil {
				t.Fatalf("RasterizeSVG(%s): %v", tc.name, err)
			}
			opaque := 0
			for y := range 32 {
				for x := range 32 {
					c := img.RGBAAt(x, y)
					if c.A == 255 {
						opaque++
						if c.R != tc.wantR || c.G != tc.wantR || c.B != tc.wantR {
							t.Fatalf("opaque pixel (%d,%d) = %+v, want monochrome %#02x", x, y, c, tc.wantR)
						}
					}
				}
			}
			if opaque == 0 {
				t.Fatalf("RasterizeSVG(%s) produced no opaque pixels", tc.name)
			}
		})
	}
}
