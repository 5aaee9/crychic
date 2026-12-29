// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestLogoutDialogsDiscloseEncryptionRecoveryRisk(t *testing.T) {
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HasSSSS = false
		s.Account.KeyBackup = state.KeyBackupUnset
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Single-device logout without recovery warns about key loss.
	a.logoutOpen.Set(true)
	app.Settle()
	app.Find("id:logout-encryption-warning")
	requireTexts(t, app, "Encryption keys on this device will be deleted. Without a recovery key or key backup, encrypted messages may become unreadable.")

	// With recovery active and another verified device, no key-loss warning.
	st.WithLock(func(s *state.Store) {
		s.Account.HasSSSS = true
		s.Account.KeyBackup = state.KeyBackupOn
	})
	devs := []matrix.OwnDeviceInfo{
		{DeviceID: "CUR", IsCurrent: true, Verified: true},
		{DeviceID: "OTHER", Verified: true},
	}
	a.ownDevices.list.Set(&devs)
	a.NotifyStateChanged()
	app.Settle()
	if app.Exists("id:logout-encryption-warning") {
		t.Fatal("logout warning shown even with recovery key and another verified device")
	}

	// With recovery active but this is the only verified device, remind about recovery key.
	onlyThis := []matrix.OwnDeviceInfo{
		{DeviceID: "CUR", IsCurrent: true, Verified: true},
		{DeviceID: "UNVER", Verified: false},
	}
	a.ownDevices.list.Set(&onlyThis)
	app.Settle()
	app.Find("id:logout-encryption-warning")
	requireTexts(t, app, "This is your only verified device. Make sure you have your recovery key saved before logging out.")

	// With key backup explicitly off, warn about key loss again.
	st.WithLock(func(s *state.Store) { s.Account.KeyBackup = state.KeyBackupOff })
	a.NotifyStateChanged()
	app.Settle()
	requireTexts(t, app, "Encryption keys on this device will be deleted. Without a recovery key or key backup, encrypted messages may become unreadable.")
	a.logoutOpen.Set(false)
	app.Settle()

	// Logout everywhere without recovery warns history will become unreadable.
	a.logoutAllOpen.Set(true)
	app.Settle()
	app.Find("id:account-logout-all-encryption-warning")
	requireTexts(t, app, "No recovery key or key backup is active. Signing out everywhere will make your encrypted message history unreadable.")

	// Logout everywhere with recovery reminds to keep recovery key saved.
	st.WithLock(func(s *state.Store) { s.Account.KeyBackup = state.KeyBackupOn })
	a.NotifyStateChanged()
	app.Settle()
	requireTexts(t, app, "Make sure you have your recovery key saved. You will need it to read encrypted history after signing back in.")
}

func TestRoomUpgradeRequiresConfirmationDialog(t *testing.T) {
	const oldRoom = id.RoomID("!old:example.org")
	const newRoom = id.RoomID("!new:example.org")

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[oldRoom] = &state.Room{ID: oldRoom, Name: "Old Room", Abbr: "OR"}
		s.Rooms[newRoom] = &state.Room{ID: newRoom, Name: "Old Room", Abbr: "OR"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{
			Loaded:             true,
			DefaultRoomVersion: "11",
			StableRoomVersions: []id.RoomVersion{"10", "11"},
		}
	}
	var calls atomic.Int32
	var gotTarget id.RoomVersion
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanUpgrade: true}
		},
		upgradeRoomVersion: func(_ context.Context, roomID id.RoomID, target id.RoomVersion) (id.RoomID, error) {
			if roomID != oldRoom {
				t.Errorf("upgrade roomID = %q, want %q", roomID, oldRoom)
			}
			gotTarget = target
			calls.Add(1)
			return newRoom, nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, oldRoom, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:          oldRoom,
			Name:        "Old Room",
			Abbr:        "OR",
			RoomVersion: "10",
		})
	})
	app.Settle()

	app.Press("id:room-upgrade-open")
	app.Settle()
	if calls.Load() != 0 {
		t.Fatal("opening upgrade confirmation must not upgrade immediately")
	}
	requireTexts(t, app, "Upgrade Room to v11?", "This creates a new room on version 11 and permanently closes this room. This cannot be undone.")

	app.Press("id:room-upgrade-cancel")
	app.Settle()
	if calls.Load() != 0 || a.roomUpgradeTarget.Get() != nil {
		t.Fatal("cancelling upgrade confirmation should not upgrade")
	}

	app.Press("id:room-upgrade-open")
	app.Settle()
	app.Press("id:room-upgrade-confirm")
	waitUntil(t, app, "room upgrade finished", func() bool {
		return calls.Load() == 1 && a.roomUpgradeTarget.Get() == nil && a.selectedRoom.Get() == newRoom
	})
	if gotTarget != "11" {
		t.Fatalf("target version = %q, want 11", gotTarget)
	}
}
