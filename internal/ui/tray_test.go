// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func startTrayApp(t *testing.T, permission core.NotificationPermission) (*App, *nsgotest.App) {
	t.Helper()
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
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
