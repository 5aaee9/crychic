// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func newSettingsSearchTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here"}
	})
	prefs := config.DefaultPreferences()
	prefs.DeveloperMode = true
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)
	return a, app
}

// Every settings entry opens its tab and finds the row it reveals there.
func TestSettingsEntriesReveal(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	en := locales.In("en")
	root := a.chatRootScope()
	for _, e := range settingsEntries {
		if e.tab == "network" || e.tab == "appearance" {
			t.Errorf("search exposes legacy settings tab %q", e.tab)
		}
		if e.shown != nil && !core.Untracked(root, func() bool { return e.shown(root) }) {
			continue
		}
		a.openSettingsEntry(en, e)
		app.Advance(0)
		app.Advance(time.Millisecond)
		if got := a.settingsReveal.Get(); got != "" {
			t.Errorf("%s %q: no row titled %q", e.tab, e.label(en), got)
			a.settingsReveal.Set("")
		}
		a.settingsOpen.Set(false)
		app.Advance(time.Second)
	}
}

// requireSettingsUnlisted fails when the search palette lists one of the
// settings labelled by labels.
func requireSettingsUnlisted(t *testing.T, a *App, labels ...func(locales.Messages) string) {
	t.Helper()
	root := a.chatRootScope()
	acts := core.Untracked(root, func() []paletteAction { return a.paletteSettings(root) })
	en := locales.In("en")
	for _, label := range labels {
		for _, act := range acts {
			if act.label == label(en) {
				t.Errorf("search lists hidden setting %q (%s)", act.label, act.description)
			}
		}
	}
}

func TestPaletteOpensSetting(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	app.Key("mod+k")
	app.Advance(0)
	app.Type("id:global-search-input", "typing")
	app.Advance(0)
	requireTexts(t, app, "Settings", "Send Typing Notifications", "Privacy & Security")
	app.Key("enter")
	app.Advance(0)
	if !a.settingsOpen.Get() || a.settingsTab.Get() != "privacy" {
		t.Fatalf("settings open = %v on %q, want the Privacy tab", a.settingsOpen.Get(), a.settingsTab.Get())
	}
	if a.settingsReveal.Get() != "" {
		t.Fatalf("the typing notifications row was not revealed")
	}
}

func TestPaletteOpensServerSettingWithoutDeveloperMode(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	a.setDeveloperMode(false)
	app.Key("mod+k")
	app.Advance(0)
	app.Type("id:global-search-input", "server")
	app.Advance(0)
	requireTexts(t, app, "Settings", "Server", "Account › Server")
	app.Key("enter")
	app.Advance(0)
	if !a.settingsOpen.Get() || a.settingsTab.Get() != "server" {
		t.Fatalf("settings open = %v on %q, want the Server tab", a.settingsOpen.Get(), a.settingsTab.Get())
	}
}
