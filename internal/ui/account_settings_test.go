// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestSwitchingSettingsTabsSkipsProfileRefetch(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	var fetches atomic.Int32
	a.getOwnTimeZoneFn = func(context.Context) (string, error) {
		fetches.Add(1)
		return "", nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	a.openSettingsTab("profile")
	app.Advance(0)
	for _, tab := range []string{"appearance", "general", "storage", "privacy", "profile"} {
		a.openSettingsTab(tab)
		app.Advance(0)
	}
	time.Sleep(50 * time.Millisecond)
	app.Advance(0)

	if n := fetches.Load(); n != 1 {
		t.Fatalf("time zone fetched %d times, want once on open", n)
	}
}

func TestProfileOpensFromIdentityHeaderOnly(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Account.DisplayName = "Me"
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	a.openSettingsTab("appearance")
	app.Settle()

	if slices.Contains(app.Texts(), "Profile") {
		t.Fatalf("settings list still has a Profile row: %v", app.Texts())
	}
	app.Press("text:Me")
	app.Settle()
	if got := a.settingsTab.Get(); got != "profile" {
		t.Fatalf("settings tab = %q after pressing the identity header, want profile", got)
	}
}

func TestVersionTapsToggleDeveloperMode(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.DeveloperMode = false
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
	var fetches atomic.Int32
	a.fetchServerInfoFn = func(context.Context, string) (matrix.ServerInfo, error) {
		fetches.Add(1)
		return matrix.ServerInfo{ServerName: "example.org"}, nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("server")
	app.Settle()
	if app.Exists(`role:dialog >> text:"Server"`) || app.Exists(`role:dialog >> text:"Development"`) {
		t.Fatal("developer tabs listed with developer mode off")
	}
	if n := fetches.Load(); n != 0 {
		t.Fatalf("hidden Server tab fetched server info %d times", n)
	}

	tapVersion := func(n int) {
		t.Helper()
		for range n {
			app.Press(`role:dialog >> text:"Version"`)
			app.Settle()
		}
	}

	a.openSettingsTab("about")
	app.Settle()
	tapVersion(4)
	if a.developerMode.GetUntracked() {
		t.Fatal("developer mode toggled before the fifth tap")
	}
	tapVersion(1)
	app.Find(`role:dialog >> text:"Development"`)
	if app.Exists(`role:dialog >> text:"Server"`) {
		t.Fatal("Server should live inside Development instead of as a top-level sidebar tab")
	}
	if !a.prefsStore.Get().DeveloperMode {
		t.Fatal("developer mode was not saved on")
	}
	if got := a.toastText.GetUntracked(); got != "You are in developer mode again!" {
		t.Fatalf("toast = %q", got)
	}

	tapVersion(5)
	if app.Exists(`role:dialog >> text:"Server"`) || app.Exists(`role:dialog >> text:"Development"`) {
		t.Fatal("developer tabs listed after leaving developer mode")
	}
	if a.prefsStore.Get().DeveloperMode {
		t.Fatal("developer mode was not saved off")
	}
	if got := a.toastText.GetUntracked(); got != "You have been evicted from developer mode!" {
		t.Fatalf("toast = %q", got)
	}
}

func TestSettingsConsolidatedSubpageNavigation(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.DeveloperMode = true
	prefs.Translation.Enabled = true
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
	a.getOwnDevicesFn = func(context.Context) ([]matrix.OwnDeviceInfo, error) {
		return []matrix.OwnDeviceInfo{{DeviceID: "DEV1", DisplayName: "Laptop", IsCurrent: true}}, nil
	}
	a.fetchServerInfoFn = func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))

	// General -> Translation -> Service -> Back -> Back.
	a.openSettingsTab("general")
	app.Settle()
	app.Press("id:settings-translation-row")
	app.Settle()
	app.Find("id:translation-service-row")
	app.Press("id:translation-service-row")
	app.Settle()
	app.Find("id:translation-default-provider")
	app.Press("label:Back")
	app.Settle()
	app.Find("id:translation-service-row")
	app.Press("label:Back")
	app.Settle()
	app.Find("id:settings-translation-row")

	// Account -> Devices -> Back.
	a.openSettingsTab("account")
	app.Settle()
	app.Press("id:settings-devices-row")
	app.Settle()
	app.Find("text:Laptop")
	app.Press("label:Back")
	app.Settle()
	app.Find("id:settings-devices-row")

	// Development -> Server -> Back.
	a.openSettingsTab("development")
	app.Settle()
	app.Press("id:settings-server-row")
	app.Settle()
	app.Find("text:https://matrix.example.org")
	app.Press("label:Back")
	app.Settle()
	app.Find("id:settings-server-row")
}
