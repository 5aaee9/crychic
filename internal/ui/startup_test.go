// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/state"
)

func TestStartupMigrationCopy(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	a.SetStartupMigration(custody.DatabaseEnablePending)
	a.SetStartupLoading()
	drv := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
	requireTexts(t, drv, "Encrypting stored data…")
	drv.Post(func() { a.SetStartupMigration(custody.DatabaseDisablePending) })
	drv.Settle()
	requireTexts(t, drv, "Decrypting stored data…")
}

func TestStartupProgressDelay(t *testing.T) {
	const (
		unlocking = "text:Unlocking local data…"
		login     = "text:Choose a Homeserver"
		failure   = "text:Could not unlock local data"
	)
	for _, tc := range []struct {
		name   string
		finish func(*App)
		want   string
	}{
		{"fast success", (*App).SetStartupReady, login},
		{"fast failure", (*App).SetStartupError, failure},
		{"slow success", nil, unlocking},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
			a.SetStartupPending()
			app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
			app.Advance(199 * time.Millisecond)
			if app.Exists(unlocking) || app.Exists(login) || app.Exists(failure) {
				t.Fatal("startup content shown before the delay")
			}
			if tc.finish != nil {
				app.Post(func() { tc.finish(a) })
				app.Settle()
				app.Find(tc.want)
			}
			app.Advance(2 * time.Millisecond)
			app.Find(tc.want)
			if tc.finish == nil {
				app.Post(a.SetStartupReady)
				app.Settle()
				app.Find(login)
			}
			if app.Exists(unlocking) {
				t.Fatal("progress shown after startup completed")
			}
		})
	}
}

func TestStartupRetryAndReady(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	a.SetStartupLoading()
	attempts := 0
	a.SetStartupRetry(func() { attempts++; a.SetStartupLoading() })
	app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
	requireTexts(t, app, "Unlocking local data…")
	if slices.Contains(app.Texts(), "Choose a Homeserver") {
		t.Fatal("login shown during startup")
	}
	app.Post(a.SetStartupError)
	app.Settle()
	requireTexts(t, app, "Could not unlock local data", "Retry")
	app.Press("text:Retry")
	if attempts != 1 {
		t.Fatalf("attempts = %d", attempts)
	}
	requireTexts(t, app, "Unlocking local data…")
	app.Post(a.SetStartupReady)
	app.Settle()
	requireTexts(t, app, "Choose a Homeserver")
}

func TestDowngradeInfoFromError(t *testing.T) {
	t.Parallel()
	if _, ok := DowngradeInfoFromError(nil, "0.2.0"); ok {
		t.Fatal("nil error matched downgrade")
	}
	if _, ok := DowngradeInfoFromError(errors.New("keychain locked"), "0.2.0"); ok {
		t.Fatal("unrelated error matched downgrade")
	}
	dbErr := fmt.Errorf("open: %w", &dbguard.DowngradeError{
		Path:         "/tmp/matrix.db",
		Table:        "version",
		Stored:       44,
		MaxSupported: 43,
	})
	info, ok := DowngradeInfoFromError(dbErr, "0.2.0")
	if !ok || info.CurrentVersion != "0.2.0" {
		t.Fatalf("db downgrade info = %+v, ok=%v", info, ok)
	}
}

func TestDowngradeBlockedView(t *testing.T) {
	quitCalls := 0
	view := DowngradeBlockedView(DowngradeInfo{
		CurrentVersion: "0.2.0",
	}, func() { quitCalls++ })
	app := nsgotest.Start(t, view, nsgotest.Size(420, 640))
	app.Find("id:startup-downgrade-view")
	requireTexts(t, app,
		"Newer data found",
		"This data was created or updated by a newer version of Crychic than 0.2.0. Downgrading is not supported. Update Crychic to continue.",
		"Quit",
	)
	if app.Exists("text:Retry") {
		t.Fatal("downgrade view must not offer Retry")
	}
	for _, txt := range app.Texts() {
		low := strings.ToLower(txt)
		if strings.Contains(low, "sqlite") || strings.Contains(low, "database") || strings.Contains(low, "schema") {
			t.Fatalf("user-facing downgrade text leaks implementation detail: %q", txt)
		}
	}
	app.Press("text:Quit")
	if quitCalls != 1 {
		t.Fatalf("quitCalls = %d, want 1", quitCalls)
	}
}

func TestDowngradeBlockedViewOffersNoQuitOnIOS(t *testing.T) {
	view := DowngradeBlockedView(DowngradeInfo{CurrentVersion: "0.2.0"}, func() {})
	app := nsgotest.Start(t, view, nsgotest.Size(402, 874), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"}))
	app.Find("id:startup-downgrade-view")
	requireTexts(t, app, "Newer data found")
	if buttons := app.Query("role:button"); len(buttons) != 0 {
		t.Fatalf("downgrade view on iOS has %d buttons, want none as an app cannot quit there", len(buttons))
	}
}

func TestPassphraseLockedAccountsOfferNoQuitOnIOS(t *testing.T) {
	_, app := startPassphraseLockedAccount(t, "secret-pass")
	app.Find(`text:"Quit"`)
	app.SetEnvironment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"})
	app.Settle()
	requireTexts(t, app, "Local data locked", "Unlock")
	if app.Exists(`text:"Quit"`) {
		t.Fatal("the page that asks for the passphrase offers to quit on iOS, where an app cannot")
	}
}

func TestStartupDowngradeCannotBeBypassed(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	a.SetStartupPending()
	retried := 0
	a.SetStartupRetry(func() { retried++ })
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 640))

	app.Post(func() {
		a.SetStartupDowngrade(DowngradeInfo{CurrentVersion: "0.2.0"})
	})
	app.Settle()

	app.Find("id:startup-downgrade-view")
	requireTexts(t, app,
		"Newer data found",
		"This data was created or updated by a newer version of Crychic than 0.2.0. Downgrading is not supported. Update Crychic to continue.",
		"Quit",
	)
	if !a.IsStartupDowngraded() {
		t.Fatal("IsStartupDowngraded() = false, want true")
	}
	if app.Exists("text:Retry") || app.Exists("text:Choose a Homeserver") {
		t.Fatal("downgrade view exposed bypass or retry UI")
	}

	// Subsequent transitions must not override the downgrade block.
	app.Post(func() {
		a.SetStartupReady()
		a.SetStartupError()
		a.SetStartupLoading()
	})
	app.Settle()
	app.Find("id:startup-downgrade-view")
	if app.Exists("text:Choose a Homeserver") || app.Exists("text:Retry") || retried != 0 {
		t.Fatal("downgrade state was bypassed")
	}
}
