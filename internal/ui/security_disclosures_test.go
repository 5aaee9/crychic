// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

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
