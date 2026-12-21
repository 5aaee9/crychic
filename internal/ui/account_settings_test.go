// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestSwitchingSettingsTabsSkipsProfileRefetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.LoggedIn = true
			s.Account.UserID = "@me:example.org"
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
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
		synctest.Wait()

		if n := fetches.Load(); n != 1 {
			t.Fatalf("time zone fetched %d times, want once on open", n)
		}
	})
}

func TestProfileOpensFromIdentityHeaderOnly(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Account.DisplayName = "Me"
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	a.openSettingsTab("appearance")
	app.Settle()

	if slices.Contains(app.Texts(), "Profile") {
		t.Fatalf("settings list still has a Profile row: %v", app.Texts())
	}
	// "Medium" on the contrast row matches too; the header comes first.
	app.Press("text:Me >> nth=0")
	app.Settle()
	if got := a.settingsTab.Get(); got != "profile" {
		t.Fatalf("settings tab = %q after pressing the identity header, want profile", got)
	}
}

func TestVersionTapsToggleDeveloperMode(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.DeveloperMode = false
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("development")
	app.Settle()
	if app.Exists(`role:dialog >> text:"Development"`) {
		t.Fatal("developer tab listed with developer mode off")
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
		t.Fatal("Server should live inside Account instead of as a top-level sidebar tab")
	}
	if !a.prefsStore.Get().DeveloperMode {
		t.Fatal("developer mode was not saved on")
	}
	if got := a.toastText.GetUntracked(); got != "You are in developer mode again!" {
		t.Fatalf("toast = %q", got)
	}

	tapVersion(5)
	if app.Exists(`role:dialog >> text:"Development"`) {
		t.Fatal("developer tab listed after leaving developer mode")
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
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

	// Account -> Server -> Back.
	app.Press("id:settings-server-row")
	app.Settle()
	app.Find("text:https://matrix.example.org")
	app.Press("label:Back")
	app.Settle()
	app.Find("id:settings-server-row")

	// Development no longer hosts Server.
	a.openSettingsTab("development")
	app.Settle()
	if app.Exists("id:settings-server-row") {
		t.Fatal("Server row still present on Development page")
	}
}
