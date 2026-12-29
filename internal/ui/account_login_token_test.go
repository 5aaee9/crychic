// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"crychic/internal/matrix/uia"

	"crychic/internal/matrix"
)

const loginTokenDialogSel = "role:dialog Log In on Another Device"

func withLoginTokenCaps(enabled bool) func(*App) {
	return func(a *App) {
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanGetLoginToken: enabled}
		}
	}
}

func TestLoginTokenRowHiddenWithoutCapability(t *testing.T) {
	_, app := newDevicesTestApp(t, withLoginTokenCaps(false))
	requireTexts(t, app, "This Device")
	if slices.Contains(app.Texts(), "Log In on Another Device") {
		t.Fatal("the row should not show when the server does not allow login codes")
	}
}

func TestLoginTokenDialogShowsCodeAndExpiry(t *testing.T) {
	now := devicesTestNow
	var calls []*uia.Auth
	a, app := newDevicesTestApp(t, withLoginTokenCaps(true), func(a *App) {
		a.nowFn = func() time.Time { return now }
		a.generateLoginTokenFn = func(_ context.Context, auth *uia.Auth) (matrix.LoginToken, error) {
			calls = append(calls, auth)
			switch {
			case auth == nil:
				return matrix.LoginToken{}, &uia.RequiredError{Session: "S", PasswordFlow: true}
			case auth.Password != "pw":
				return matrix.LoginToken{}, &uia.RequiredError{Session: "S", PasswordFlow: true, Rejected: true}
			}
			return matrix.LoginToken{Token: "CODE-" + string(rune('A'+len(calls))), ExpiresAt: now.Add(2 * time.Minute)}, nil
		}
	})
	requireTexts(t, app, "Log In on Another Device", "Get a one-time code for a new device")
	app.Press("id:devices-login-token")
	app.Settle()
	if !a.hasModal("login-token") {
		t.Fatal("dialog did not open")
	}
	if len(calls) != 0 {
		t.Fatal("opening the dialog must not request a code")
	}

	app.Press("id:login-token-get")
	waitUntil(t, app, "password asked", func() bool { return slices.Contains(app.Texts(), "Password") })
	app.Type(loginTokenDialogSel+" >> role:textbox", "bad")
	app.Press("id:login-token-get")
	waitUntil(t, app, "rejected", func() bool { return slices.Contains(app.Texts(), "Authentication failed") })
	app.Type(loginTokenDialogSel+" >> role:textbox", "pw")
	app.Press("id:login-token-get")
	waitUntil(t, app, "code shown", func() bool { return slices.Contains(app.Texts(), "CODE-D") })
	requireTexts(t, app, "Expires in 2:00", "Close")
	if slices.Contains(app.Texts(), "Password") {
		t.Fatal("password entry should go away once the code shows")
	}
	if last := calls[len(calls)-1]; last == nil || last.Session != "S" || last.Password != "pw" {
		t.Fatalf("last auth = %+v", last)
	}

	now = now.Add(61 * time.Second)
	app.Advance(61 * time.Second)
	app.Settle()
	requireTexts(t, app, "Expires in 0:59")

	now = now.Add(59 * time.Second)
	app.Advance(59 * time.Second)
	app.Settle()
	requireTexts(t, app, "This code has expired", "Get New Code")
	if slices.Contains(app.Texts(), "Close") {
		t.Fatal("an expired code should offer a new one, not Close")
	}

	// A new code asks for the password again: the server re-prompts each time.
	app.Press("id:login-token-get")
	waitUntil(t, app, "password asked again", func() bool { return slices.Contains(app.Texts(), "Password") })
	if slices.Contains(app.Texts(), "CODE-D") {
		t.Fatal("the expired code should be cleared")
	}
	app.Type(loginTokenDialogSel+" >> role:textbox", "pw")
	app.Press("id:login-token-get")
	waitUntil(t, app, "new code shown", func() bool { return slices.Contains(app.Texts(), "CODE-F") })
	requireTexts(t, app, "Expires in 2:00")

	app.Press("id:login-token-close")
	app.Settle()
	if a.hasModal("login-token") {
		t.Fatal("Close should close the dialog")
	}
	app.Press("id:devices-login-token")
	app.Settle()
	if slices.Contains(app.Texts(), "CODE-F") {
		t.Fatal("reopening should not show the old code")
	}
}

func TestLoginTokenDialogErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{matrix.ErrLoginTokenRateLimited, "Too many codes requested. Try again later."},
		{matrix.ErrLoginTokenUnavailable, "This account cannot create login codes."},
	} {
		_, app := newDevicesTestApp(t, withLoginTokenCaps(true), func(a *App) {
			a.generateLoginTokenFn = func(context.Context, *uia.Auth) (matrix.LoginToken, error) {
				return matrix.LoginToken{}, tc.err
			}
		})
		app.Press("id:devices-login-token")
		app.Settle()
		app.Press("id:login-token-get")
		waitUntil(t, app, tc.want, func() bool { return slices.Contains(app.Texts(), tc.want) })
	}
}

func TestLoginTokenCountdown(t *testing.T) {
	for _, tc := range []struct {
		left time.Duration
		want string
	}{
		{2 * time.Minute, "2:00"},
		{119*time.Second + time.Millisecond, "2:00"},
		{59 * time.Second, "0:59"},
		{time.Millisecond, "0:01"},
	} {
		if got := loginTokenCountdown(tc.left); got != tc.want {
			t.Errorf("loginTokenCountdown(%v) = %q, want %q", tc.left, got, tc.want)
		}
	}
}
