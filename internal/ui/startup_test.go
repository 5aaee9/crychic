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
	appErr := fmt.Errorf("wrap: %w", &dbguard.AppDowngradeError{
		CurrentBuild:    "2027.101.0",
		CurrentVersion:  "0.2.0",
		RecordedBuild:   "2027.105.93005",
		RecordedVersion: "0.3.0-beta.1",
	})
	info, ok := DowngradeInfoFromError(appErr, "0.2.0")
	if !ok || info.CurrentVersion != "0.2.0" || info.RequiredVersion != "0.3.0-beta.1" {
		t.Fatalf("app downgrade info = %+v, ok=%v", info, ok)
	}
	dbErr := fmt.Errorf("open: %w", &dbguard.DowngradeError{
		Path:         "/tmp/matrix.db",
		Table:        "version",
		Stored:       44,
		MaxSupported: 43,
	})
	info, ok = DowngradeInfoFromError(dbErr, "0.2.0")
	if !ok || info.CurrentVersion != "0.2.0" || info.RequiredVersion != "" {
		t.Fatalf("db downgrade info = %+v, ok=%v", info, ok)
	}
}

func TestDowngradeBlockedView(t *testing.T) {
	quitCalls := 0
	view := DowngradeBlockedView(DowngradeInfo{
		CurrentVersion:  "0.2.0",
		RequiredVersion: "0.3.0",
	}, func() { quitCalls++ }, nil)
	app := nsgotest.Start(t, view, nsgotest.Size(420, 640))
	app.Find("id:startup-downgrade-view")
	requireTexts(t, app,
		"Newer data found",
		"This data was last opened with Crychic 0.3.0, which is newer than this version (0.2.0). Downgrading is not supported. Update Crychic to continue.",
		"Quit",
	)
	if app.Exists("text:Retry") || app.Exists("text:Continue anyway") {
		t.Fatal("downgrade view must not offer Retry or Continue without bypass callback")
	}
	for range downgradeBypassTaps + 2 {
		app.MouseDown("id:startup-downgrade-icon", core.MouseButtonLeft)
		app.MouseUp("id:startup-downgrade-icon", core.MouseButtonLeft)
	}
	if app.Exists("text:Continue anyway") {
		t.Fatal("nil onContinue downgrade view unlocked continue button")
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

func TestDowngradeBlockedViewBypassAfterFiveTaps(t *testing.T) {
	continueCalls := 0
	view := DowngradeBlockedView(DowngradeInfo{
		CurrentVersion:  "0.2.0",
		RequiredVersion: "0.3.0",
	}, func() {}, func() { continueCalls++ })
	app := nsgotest.Start(t, view, nsgotest.Size(420, 640))
	app.Find("id:startup-downgrade-view")

	for i := range downgradeBypassTaps - 1 {
		app.Press("id:startup-downgrade-icon")
		if app.Exists("text:Continue anyway") {
			t.Fatalf("continue button appeared early on tap %d", i+1)
		}
	}
	// Waiting past the tap window resets the sequence.
	app.Advance(downgradeBypassTimeout + 100*time.Millisecond)
	app.Press("id:startup-downgrade-icon")
	if app.Exists("text:Continue anyway") {
		t.Fatal("continue button appeared after timeout reset")
	}

	// Four more quick taps complete the 5-tap sequence.
	for range downgradeBypassTaps - 1 {
		app.Press("id:startup-downgrade-icon")
	}
	app.Find("text:Continue anyway")
	app.Press("text:Continue anyway")
	if continueCalls != 1 {
		t.Fatalf("continueCalls = %d, want 1", continueCalls)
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

	for range downgradeBypassTaps + 2 {
		app.MouseDown("id:startup-downgrade-icon", core.MouseButtonLeft)
		app.MouseUp("id:startup-downgrade-icon", core.MouseButtonLeft)
	}
	if app.Exists("text:Continue anyway") {
		t.Fatal("database downgrade view unlocked continue button")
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
