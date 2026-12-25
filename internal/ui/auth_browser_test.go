// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const testSignInPage = "https://auth.example.org/authorize"

// newIOSSignInApp opens the account creation page of a server that only signs
// up in the browser, on an iPhone. The server hears each callback on got.
func newIOSSignInApp(t *testing.T, answer func(nsgotest.AuthSession) (string, error)) (a *App, app *nsgotest.App, got chan string) {
	t.Helper()
	got = make(chan string, 1)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.Initialized = true })
	a = NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.loginAuthOverride = &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{
				HomeserverURL:         "https://example.org",
				ServerName:            "example.org",
				SupportsOAuth:         true,
				SupportsOAuthRegister: true,
			}, nil
		},
		regBrowser: func(ctx context.Context, _ *matrix.LoginInfo, _ func(string) matrix.AuthCallbackCopy, browser matrix.AuthBrowser) error {
			if browser.Open != nil || browser.Session == nil {
				return errors.New("the browser would suspend the app")
			}
			callback, err := browser.Session(ctx, testSignInPage, "/callback")
			if err == nil {
				got <- callback
			}
			return err
		},
	}
	app = nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSIOS, Idiom: core.IdiomPhone,
	}))
	app.AuthAnswer = answer
	advanceToLoginStep2(t, app, "matrix.org", "Log in to example.org")
	app.Press("id:login-create-account")
	app.Settle()
	app.Press("id:register-browser-button")
	waitUntil(t, app, "sign-in session opened", func() bool {
		return len(app.AuthSessions) == 1 && app.AuthSessions[0].URL != ""
	})
	return a, app, got
}

func waitingForBrowser(app *nsgotest.App) bool {
	return slices.Contains(app.Texts(), "Waiting for Browser")
}

func TestIOSSignInSession(t *testing.T) {
	a, app, got := newIOSSignInApp(t, func(s nsgotest.AuthSession) (string, error) {
		return s.Redirect + "?code=abc", nil
	})
	waitUntil(t, app, "account created", func() bool { return a.toastText.Get() == "Account created" })
	if callback, want := <-got, matrix.AuthRedirectScheme+":/callback?code=abc"; callback != want {
		t.Fatalf("callback = %q, want %q", callback, want)
	}
	if s := app.AuthSessions[0]; s.URL != testSignInPage {
		t.Fatalf("session shows %q", s.URL)
	}
	if len(app.OpenedURLs) != 0 {
		t.Fatalf("also opened %q in the browser", app.OpenedURLs)
	}
}

func TestIOSSignInSessionClosedByUser(t *testing.T) {
	a, app, _ := newIOSSignInApp(t, func(nsgotest.AuthSession) (string, error) {
		return "", core.AuthCancelled
	})
	waitUntil(t, app, "sign-in given up", func() bool { return !waitingForBrowser(app) })
	for _, text := range app.Texts() {
		if text == context.Canceled.Error() || text == core.AuthCancelled.Error() {
			t.Fatalf("closing the session shows the error %q", text)
		}
	}
	if toast := a.toastText.Get(); toast != "" {
		t.Fatalf("toast = %q", toast)
	}
}

func TestIOSSignInSessionClosesWithItsView(t *testing.T) {
	_, app, _ := newIOSSignInApp(t, nil)
	if !waitingForBrowser(app) {
		t.Fatal("the button does not show that the session is open")
	}
	app.Press("id:login-back-button")
	waitUntil(t, app, "session closed", func() bool { return app.AuthSessions[0].Cancelled })
}
