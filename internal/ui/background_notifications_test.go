// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/secretstore/secretstoretest"
)

func TestBackgroundRefreshFollowsNotificationSwitches(t *testing.T) {
	core.OnBackgroundRefresh(func(*core.BackgroundRefresh) error { return nil })
	t.Cleanup(func() { core.OnBackgroundRefresh(nil) })
	a, _, alice, bob, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{}, nsgotest.BackgroundRefresh(),
		nsgotest.Environment(core.Environment{OS: core.OSAndroid, Locale: "zh-CN"}))
	scheduled := func(what string, want time.Duration) {
		t.Helper()
		waitUntil(t, app, what, func() bool { return app.BackgroundRefreshInterval() == want })
	}
	scheduled("refreshes scheduled", core.MinBackgroundRefreshInterval)
	if got := a.prefsStore.Get().ShownLanguage; got != "zh-Hans" {
		t.Errorf("saved language = %q, want zh-Hans", got)
	}

	alice.Prefs.SetNotificationsEnabled(false)
	a.NotifyStateChanged()
	app.Settle()
	scheduled("refreshes kept for the other account", core.MinBackgroundRefreshInterval)
	bob.Prefs.SetNotificationsEnabled(false)
	a.NotifyStateChanged()
	scheduled("refreshes cancelled", 0)
	alice.Prefs.SetNotificationsEnabled(true)
	a.NotifyStateChanged()
	scheduled("refreshes scheduled again", core.MinBackgroundRefreshInterval)
}

func TestBackgroundRefreshRelaxesWhenUnifiedPushActive(t *testing.T) {
	core.OnBackgroundRefresh(func(*core.BackgroundRefresh) error { return nil })
	t.Cleanup(func() { core.OnBackgroundRefresh(nil) })
	mobile.OnPush(func(*mobile.PushRun) error { return nil })
	t.Cleanup(func() { mobile.OnPush(nil) })
	ntfy := mobile.PushDistributor{ID: "io.heckel.ntfy", Name: "ntfy"}
	a, _, alice, _, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{},
		nsgotest.BackgroundRefresh(),
		nsgotest.Push(ntfy),
		nsgotest.Environment(androidWith(core.LifecycleActive)))
	scheduled := func(what string, want time.Duration) {
		t.Helper()
		waitUntil(t, app, what, func() bool { return app.BackgroundRefreshInterval() == want })
	}

	// No distributor chosen: stays at 15m polling.
	scheduled("initial 15m refresh", core.MinBackgroundRefreshInterval)

	// Distributor selected but pending endpoint: stays at 15m polling.
	a.savePrefs(func(p *config.Preferences) { p.PushDistributor = ntfy.ID })
	waitUntil(t, app, "registered pending", func() bool {
		_, ok := app.PushRegistrations()[alice.ID]
		return ok
	})
	scheduled("pending push keeps 15m refresh", core.MinBackgroundRefreshInterval)

	// Distributor confirms endpoint: relaxes to 3h fallback.
	if err := app.DeliverPush(t.Context(), mobile.PushEvent{
		Kind: mobile.PushRegistered, Instance: alice.ID, Endpoint: "https://ntfy.sh/up1",
	}); err != nil {
		t.Fatal(err)
	}
	a.OnPushRegistered()
	scheduled("active push relaxes to 3h fallback", pushFallbackRefreshInterval)

	// Turning push off returns to 15m polling.
	a.savePrefs(func(p *config.Preferences) { p.PushDistributor = "" })
	scheduled("push off restores 15m refresh", core.MinBackgroundRefreshInterval)
}

func TestBackgroundNotifier(t *testing.T) {
	_, mgr, alice, bob, _ := newMultiAccountTestApp(t)
	prefs := config.DefaultPreferences()
	prefs.ShownLanguage = "zh-Hans"
	var shown []core.Notification
	var closed []string
	b := NewBackgroundNotifier(mgr, prefs, func(n core.Notification) (bool, error) {
		shown = append(shown, n)
		return true, nil
	}, func(notificationID string) error {
		closed = append(closed, notificationID)
		return nil
	}, zerolog.Nop())
	bob.Prefs.SetNotificationsEnabled(false)
	for _, account := range []string{bob.ID, "removed", alice.ID} {
		b.OnAccountNotification(matrix.Notification{
			AccountID: account, AccountDisplayName: "Alice", RoomID: "!band:example.org", RoomName: "Band", Messages: []matrix.NotificationMessage{{SenderName: "Bob", Encrypted: true}},
		})
	}
	b.Wait()
	if len(shown) != 1 {
		t.Fatalf("shown = %+v, want only Alice's", shown)
	}
	if got := shown[0]; got.ID != roomNotificationIDFor(alice.ID, "!band:example.org") || got.Title != "Band (Alice)" || got.Body != "Bob：加密消息" {
		t.Fatalf("shown %q, %q, %q", got.ID, got.Title, got.Body)
	}
	// Read elsewhere, also one an earlier run showed.
	b.OnAccountNotificationsDismissed(alice.ID, "!band:example.org")
	if want := []string{roomNotificationIDFor(alice.ID, "!band:example.org")}; !slices.Equal(closed, want) {
		t.Fatalf("closed %v, want %v", closed, want)
	}
}
