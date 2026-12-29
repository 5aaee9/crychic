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

func TestRemovalDialogReopenedDuringExit(t *testing.T) {
	a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"})
	const room = id.RoomID("!r1:example.org")
	type removal struct {
		user   id.UserID
		reason string
		redact bool
	}
	calls := make(chan removal, 1)
	a.banUserFn = func(_ context.Context, _ id.RoomID, uid id.UserID, reason string, redact bool) error {
		calls <- removal{uid, reason, redact}
		return nil
	}
	a.openModerationConfirm(room, "@alice:example.org", "Alice", "kick")
	app.Advance(time.Second)
	app.Type("role:dialog >> role:textbox", "old reason")
	app.Press("label:Delete messages")
	entry := a.modalHost.findByKey("moderation-confirm")
	a.dismissModal("moderation-confirm")
	app.Advance(0)
	a.openModerationConfirm(room, "@bob:example.org", "Bob", "ban")
	app.Advance(time.Second)
	if entry == nil || a.modalHost.findByKey("moderation-confirm") != entry {
		t.Fatal("expected the exiting moderation popup to be reused")
	}
	app.Press("label:Ban")
	select {
	case got := <-calls:
		if got != (removal{user: "@bob:example.org"}) {
			t.Fatalf("ban after reopening = %+v", got)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for ban")
	}
}

func TestRemovalDialogHideMessagesToggle(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)

	type removalCall struct {
		action       string
		roomID       id.RoomID
		userID       id.UserID
		reason       string
		redactEvents bool
	}
	calls := make(chan removalCall, 3)
	record := func(action string) func(context.Context, id.RoomID, id.UserID, string, bool) error {
		return func(_ context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error {
			calls <- removalCall{action: action, roomID: roomID, userID: userID, reason: reason, redactEvents: redactEvents}
			return nil
		}
	}
	a.kickUserFn = record("kick")
	a.banUserFn = record("ban")

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	a.openModerationConfirm("!room:example.org", "@bob:example.org", "Bob", "kick")
	app.Advance(0)
	app.Press("label:Delete messages")
	app.Advance(0)
	app.Press("label:Kick")
	select {
	case got := <-calls:
		if got.action != "kick" || got.userID != "@bob:example.org" || !got.redactEvents {
			t.Fatalf("kick call = %+v, want redactEvents=true", got)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for kick call")
	}
	waitUntil(t, app, "kick dialog closed", func() bool { return !a.hasModal("moderation-confirm") })

	// Ban dialog shows the toggle, off by default; toggling sends redactEvents=true.
	a.openModerationConfirm("!room:example.org", "@bob:example.org", "Bob", "ban")
	app.Advance(0)
	app.Find("label:Delete messages")
	app.Press("label:Delete messages")
	app.Advance(0)
	app.Press("label:Ban")
	select {
	case got := <-calls:
		if got.action != "ban" || got.roomID != "!room:example.org" || got.userID != "@bob:example.org" || !got.redactEvents {
			t.Fatalf("first ban call = %+v, want redactEvents=true", got)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for ban call")
	}
	waitUntil(t, app, "ban dialog closed", func() bool { return !a.hasModal("moderation-confirm") })

	// Reopening ban resets the toggle back to off.
	a.openModerationConfirm("!room:example.org", "@carol:example.org", "Carol", "ban")
	app.Advance(0)
	app.Press("label:Ban")
	select {
	case got := <-calls:
		if got.userID != "@carol:example.org" || got.redactEvents {
			t.Fatalf("second ban call = %+v, want redactEvents=false after reopen", got)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for second ban call")
	}
}
