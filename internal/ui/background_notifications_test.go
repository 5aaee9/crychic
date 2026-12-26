// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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
			AccountID: account, AccountDisplayName: "Alice", RoomID: "!band:example.org", RoomName: "Band", Sender: "Bob", Encrypted: true,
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
