// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"crychic/internal/matrix"
)

func loginTokenTestFake(info matrix.LoginInfo, tokenFn func(context.Context, *matrix.LoginInfo, string) error) *fakeLoginAuth {
	return &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			i := info
			return &i, nil
		},
		tokenFn: tokenFn,
	}
}

func TestLoginPageHidesLoginCodeWithoutSupport(t *testing.T) {
	fake := loginTokenTestFake(matrix.LoginInfo{
		HomeserverURL: "https://hs.example.org", ServerName: "hs.example.org", SupportsPassword: true,
	}, nil)
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to hs.example.org")
	if app.Exists("id:login-use-token") {
		t.Fatal("Use a Login Code shown on a server that does not accept codes")
	}
}

func TestLoginPageLogsInWithCode(t *testing.T) {
	var mu sync.Mutex
	var got []string
	fake := loginTokenTestFake(matrix.LoginInfo{
		HomeserverURL: "https://hs.example.org", ServerName: "hs.example.org", SupportsPassword: true, SupportsLoginToken: true,
	}, func(_ context.Context, info *matrix.LoginInfo, token string) error {
		mu.Lock()
		got = append(got, info.HomeserverURL+" "+token)
		mu.Unlock()
		if token != "GOOD" {
			return matrix.ErrLoginTokenInvalid
		}
		return nil
	})
	a, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to hs.example.org")

	app.Press("id:login-use-token")
	app.Settle()
	requireTexts(t, app, "Login Code", "On a device where you're already logged in, get a login code and enter it here.")
	if slices.Contains(app.Texts(), "Username") {
		t.Fatal("the password form should give way to the code entry")
	}

	app.Press("id:login-token-submit")
	app.Settle()
	requireTexts(t, app, "Enter the login code.")

	app.Type("id:login-token-entry >> role:textbox", "  BAD ")
	app.Press("id:login-token-submit")
	waitUntil(t, app, "invalid code", func() bool {
		return slices.Contains(app.Texts(), "This code is wrong, already used, or expired.")
	})

	app.Clear("id:login-token-entry >> role:textbox")
	app.Type("id:login-token-entry >> role:textbox", "GOOD")
	app.Press("id:login-token-submit")
	waitUntil(t, app, "signed in", func() bool { return a.toastText.Get() == "Signed in" })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, []string{"https://hs.example.org BAD", "https://hs.example.org GOOD"}) {
		t.Fatalf("calls = %q", got)
	}
	if hs := a.prefsStore.Get().LastHomeserver; hs != "https://hs.example.org" {
		t.Fatalf("LastHomeserver = %q", hs)
	}
}

func TestLoginPageBackFromCodeEntry(t *testing.T) {
	fake := loginTokenTestFake(matrix.LoginInfo{
		HomeserverURL: "https://hs.example.org", ServerName: "hs.example.org", SupportsPassword: true, SupportsLoginToken: true,
	}, nil)
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to hs.example.org")
	app.Press("id:login-use-token")
	app.Settle()
	app.Press("id:login-back-button")
	app.Settle()
	requireTexts(t, app, "Log in to hs.example.org", "Username")
	if !app.Exists("id:login-use-token") {
		t.Fatal("Back should return to the login methods")
	}
}

func TestLoginPageCodeOnlyServer(t *testing.T) {
	fake := loginTokenTestFake(matrix.LoginInfo{
		HomeserverURL: "https://hs.example.org", ServerName: "hs.example.org", SupportsLoginToken: true,
	}, nil)
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to hs.example.org")
	if !app.Exists("id:login-token-entry") {
		t.Fatal("a server that only accepts codes should show the code entry at once")
	}
}
