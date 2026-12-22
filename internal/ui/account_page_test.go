// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
)

func managedAt(mgmt *matrix.AccountManagement) func(*App) {
	return func(a *App) {
		a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) { return mgmt, nil }
	}
}

func TestAccountPageOpensManagement(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{
		URI:     "https://auth.example.org/account",
		Actions: []matrix.AccountManagementAction{matrix.AccountManagementActionProfile, matrix.AccountManagementActionAccountDeactivate},
	}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	requireTexts(t, app, "Manage Account", "auth.example.org", "Deactivate Account")

	app.Press("id:account-manage")
	app.Press("id:account-deactivate-page")
	app.Settle()
	want := []string{
		"https://auth.example.org/account?action=org.matrix.profile",
		"https://auth.example.org/account?action=org.matrix.account_deactivate",
	}
	if !slices.Equal(app.OpenedURLs, want) {
		t.Fatalf("OpenedURLs = %v, want %v", app.OpenedURLs, want)
	}
}

func TestAccountControlsHiddenForAccountPage(t *testing.T) {
	f := newFakeThreePIDs(identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "alice@example.org"})
	a, app := newAccountTestApp(t, withThreePIDs(f), managedAt(&matrix.AccountManagement{URI: "https://auth.example.org/account"}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	app.Settle()
	for _, id := range []string{
		"account-change-password", "account-logout-all", "account-deactivate",
		// The page does not list the deactivate action.
		"account-deactivate-page",
	} {
		if app.Exists("id:" + id) {
			t.Errorf("%s shown for an account managed on its account page", id)
		}
	}
	for _, text := range []string{"Permanently close this account", "Email Addresses"} {
		if slices.Contains(app.Texts(), text) {
			t.Errorf("%q shown for an account managed on its account page", text)
		}
	}
	if slices.Contains(f.calls, "list") {
		t.Error("addresses fetched for an account managed on its account page")
	}

	app.Press("id:account-manage")
	app.Settle()
	if !slices.Equal(app.OpenedURLs, []string{"https://auth.example.org/account"}) {
		t.Fatalf("OpenedURLs = %v", app.OpenedURLs)
	}
}

func TestAccountPageWithoutURI(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	requireTexts(t, app, "Account Managed by Your Server")
	if app.Exists("id:account-manage") {
		t.Fatal("there is no page to open")
	}
}

func TestAccountPageHiddenForClientServer(t *testing.T) {
	a, app := newAccountTestApp(t)
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	if app.Exists("id:account-manage") || slices.Contains(app.Texts(), "Account Managed by Your Server") {
		t.Fatal("accounts Crychic manages have no account page")
	}
}
