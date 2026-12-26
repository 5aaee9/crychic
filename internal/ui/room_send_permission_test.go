// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestSendBlockedRoomReplacesComposerWithBanner(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	const rid = id.RoomID("!r1:example.org")
	allowed := false
	a.canSendInRoomFn = func(id.RoomID) bool { return allowed }
	a.composer.text.Set("draft kept")
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Settle()

	const banner = "You don't have permission to send messages in this room"
	requireTexts(t, app, banner)
	if len(app.Query("id:send-blocked-banner")) != 1 {
		t.Fatal("send-blocked banner missing")
	}
	if a.composerCanSend(a.composer) {
		t.Fatal("composer should not send without permission")
	}
	if a.canComposeIn(rid) {
		t.Fatal("canComposeIn should be false without permission")
	}

	own := &state.Message{RoomID: rid, EventID: "$own", Sender: "@me:example.org", Body: "mine"}
	if a.canEditMessage(own) {
		t.Fatal("edit should be hidden without permission")
	}
	sections := resolveMessageMenuSections(a.buildMessageMenuSections(messageMenuTarget{
		Kind:    messageMenuText,
		Message: func() *state.Message { return own },
	}))
	for _, sec := range sections {
		for _, entry := range sec.Entries {
			for _, id := range []string{entry.Action.ID, entry.Primary.ID, entry.Secondary.ID} {
				if slices.Contains([]string{"reply", "reply-in-thread", "edit"}, id) {
					t.Fatalf("compose action %q should be hidden without permission", id)
				}
			}
		}
	}

	// Regaining the power level brings the composer back with its draft.
	allowed = true
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Settle()
	if slices.Contains(app.Texts(), banner) || len(app.Query("id:send-blocked-banner")) != 0 {
		t.Fatal("banner should go away once sending is allowed")
	}
	if !a.composerCanSend(a.composer) {
		t.Fatal("composer should send the kept draft once allowed")
	}
	if got := a.composer.text.Get(); got != "draft kept" {
		t.Fatalf("draft = %q, want it kept", got)
	}
	if !a.canEditMessage(own) {
		t.Fatal("own message should be editable once allowed")
	}
	if !a.canComposeIn(rid) {
		t.Fatal("canComposeIn should be true once allowed")
	}
}
