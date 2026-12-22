// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/custody"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	loginStorageTitle = "text:System secure storage is unavailable"
	loginTurnOff      = `text:"Turn Off Encryption"`
)

func requireLoginAfterTurningEncryptionOff(t *testing.T, a *App, mgr *matrix.AccountManager, app *nsgotest.App) {
	t.Helper()
	app.WaitFor(loginStorageTitle, uiWaitLimit)
	if !mgr.DatabaseEncryptionEnabled() || mgr.PendingSession() != nil {
		t.Fatal("encryption was turned off without the user asking")
	}
	app.Press(loginTurnOff)
	waitUntil(t, app, "login session", func() bool {
		pending := mgr.PendingSession()
		return a.loginSessionErr.Get() == nil && pending != nil && a.matrix == pending.Service
	})
	if slices.Contains(app.Texts(), "Turn Off Encryption") {
		t.Fatal("login page still blocked")
	}
	if mgr.DatabaseEncryptionEnabled() {
		t.Fatal("encryption still on")
	}
}

func TestLoginAfterLastLogoutWithoutSecureStorage(t *testing.T) {
	a, mgr, _, _, app := newMultiAccountTestAppWith(t, nil)
	if err := mgr.EnablePassphrase(t.Context(), "pass"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetDatabaseEncryption(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	for range 2 {
		left := mgr.AccountCount() - 1
		done := false
		a.postToRoot(func(cx *core.Scope) { a.logOutAccount(cx, "", func() { done = true }) })
		waitUntil(t, app, "logout", func() bool { return done && mgr.AccountCount() == left })
	}
	requireLoginAfterTurningEncryptionOff(t, a, mgr, app)
}

// newBlockedLoginTestApp starts without accounts, with encryption on and no
// place to keep its key.
func newBlockedLoginTestApp(t *testing.T) (*App, *matrix.AccountManager, *nsgotest.App) {
	t.Helper()
	dirs := config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
	prefs := configtest.PrefsStore(t, dirs.Config, config.DefaultPreferences())
	if err := prefs.DB().SetDatabaseEncryptionEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	mgr := matrix.NewAccountManager(dirs, prefs, zerolog.Nop(), nil)
	t.Cleanup(mgr.FlushAndStop)
	if err := mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err := mgr.EnsureLoginSession(t.Context())
	if !errors.Is(err, custody.ErrDatabaseEncryptionUnavailable) {
		t.Fatalf("login session error = %v", err)
	}
	a := NewApp(dirs, prefs, state.NewStore())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720))
	a.BindAccountManager(mgr)
	a.SetLoginSessionError(err)
	a.NotifyStateChanged()
	return a, mgr, app
}

func TestStartupLoginWithoutSecureStorage(t *testing.T) {
	a, mgr, app := newBlockedLoginTestApp(t)
	requireLoginAfterTurningEncryptionOff(t, a, mgr, app)
}

func TestLoginRetryKeepsEncryption(t *testing.T) {
	a, mgr, app := newBlockedLoginTestApp(t)
	stale := fmt.Errorf("before the retry: %w", custody.ErrDatabaseEncryptionUnavailable)
	a.SetLoginSessionError(stale)
	app.WaitFor(loginStorageTitle, uiWaitLimit)
	app.Press(`text:"Retry"`)
	waitUntil(t, app, "the retry to finish", func() bool { return a.loginSessionErr.Get() != stale })
	app.WaitFor(loginStorageTitle, uiWaitLimit)
	if !mgr.DatabaseEncryptionEnabled() || mgr.PendingSession() != nil {
		t.Fatal("retrying turned encryption off")
	}
}

func TestLoginUnavailableForOtherReasonKeepsEncryption(t *testing.T) {
	a, _, _, _, app := newMultiAccountTestApp(t)
	a.addingAccount.Set(true)
	a.SetLoginSessionError(errors.New("disk is full"))
	app.WaitFor("text:Could not start sign-in", uiWaitLimit)
	app.Find(`text:"Retry"`)
	if slices.Contains(app.Texts(), "Turn Off Encryption") {
		t.Fatal("offered to turn encryption off for an unrelated failure")
	}
}
