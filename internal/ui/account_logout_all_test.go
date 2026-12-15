// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"

	"maunium.net/go/mautrix"

	"crychic/internal/matrix"
)

func TestAccountLogoutAll(t *testing.T) {
	calls := 0
	a, app := newAccountTestApp(t, func(a *App) {
		a.logoutAllFn = func(context.Context) error {
			calls++
			if calls == 1 {
				return mautrix.MForbidden
			}
			return nil
		}
	})
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })

	app.Press("id:account-logout-all")
	app.Settle()
	requireTexts(t, app, "Every device signed in to this account will be signed out, including this one.")

	app.Press("id:account-logout-all-confirm")
	waitUntil(t, app, "first attempt done", func() bool { return calls == 1 })
	app.Settle()
	if !a.logoutAllOpen.GetUntracked() {
		t.Fatal("a failed attempt should keep the dialog open")
	}

	app.Press("id:account-logout-all-confirm")
	waitUntil(t, app, "signed out", func() bool { return a.toastText.GetUntracked() == "Logged out" })
	if a.logoutAllOpen.GetUntracked() || a.settingsOpen.GetUntracked() {
		t.Fatal("the dialog and settings should close")
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestAccountLogoutAllHidden(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{URI: "https://auth.example.org/account"}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	if app.Exists("id:account-logout-all") {
		t.Fatal("OAuth 2.0 servers list sessions on their account page")
	}
}
