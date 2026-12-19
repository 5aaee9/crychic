// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
)

func TestBanDialogHideMessagesToggle(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)

	type banCall struct {
		roomID       id.RoomID
		userID       id.UserID
		reason       string
		redactEvents bool
	}
	calls := make(chan banCall, 2)
	a.banUserFn = func(_ context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error {
		calls <- banCall{roomID: roomID, userID: userID, reason: reason, redactEvents: redactEvents}
		return nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Kick dialog must not show the hide-messages toggle.
	a.openModerationConfirm("!room:example.org", "@bob:example.org", "Bob", "kick")
	app.Advance(0)
	if len(app.Query("label:Hide recent messages")) != 0 {
		t.Fatal("kick dialog unexpectedly showed Hide recent messages switch")
	}

	// Ban dialog shows the toggle, off by default; toggling sends redactEvents=true.
	a.openModerationConfirm("!room:example.org", "@bob:example.org", "Bob", "ban")
	app.Advance(0)
	app.Find("label:Hide recent messages")
	app.Press("label:Hide recent messages")
	app.Advance(0)
	app.Press("label:Ban")
	select {
	case got := <-calls:
		if got.roomID != "!room:example.org" || got.userID != "@bob:example.org" || !got.redactEvents {
			t.Fatalf("first ban call = %+v, want redactEvents=true", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ban call")
	}
	for range 10 {
		app.Advance(10 * time.Millisecond)
		if a.modActionTarget.Get() == nil {
			break
		}
	}

	// Reopening ban resets the toggle back to off.
	a.openModerationConfirm("!room:example.org", "@carol:example.org", "Carol", "ban")
	app.Advance(0)
	app.Press("label:Ban")
	select {
	case got := <-calls:
		if got.userID != "@carol:example.org" || got.redactEvents {
			t.Fatalf("second ban call = %+v, want redactEvents=false after reopen", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second ban call")
	}
}
