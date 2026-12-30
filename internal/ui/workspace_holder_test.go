// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "testing"

func TestWorkspaceKeepsConversationAcrossPaneChanges(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 24, 600, 720, nil)
	a.selectRoom(rid)
	app.Advance(motionNav)
	app.Settle()

	const draft = "unsent draft"
	app.Type(composerEditorSel, draft)
	app.Settle()
	timeline := app.Find("id:chat-timeline-scroll").ID
	editor := app.Find(composerEditorTextbox).ID
	check := func(single bool) {
		t.Helper()
		if a.isSinglePane() != single || a.selectedRoom.GetUntracked() != rid {
			t.Fatalf("mode = %v, room = %q, want single pane = %v, room = %q", a.layoutMode(), a.selectedRoom.GetUntracked(), single, rid)
		}
		if got := app.Find("id:chat-timeline-scroll").ID; got != timeline {
			t.Fatalf("timeline remounted: %v -> %v", timeline, got)
		}
		if box := app.Find(composerEditorTextbox); box.ID != editor || !box.Focused {
			t.Fatalf("composer ID = %v, want %v; focused = %v", box.ID, editor, box.Focused)
		}
		if got := a.composer.markdownUntracked(); got != draft {
			t.Fatalf("draft = %q, want %q", got, draft)
		}
	}
	check(true)
	app.Resize(900, 720)
	app.Settle()
	check(false)
	app.Resize(600, 720)
	app.Settle()
	check(true)
}

func TestWorkspaceDisposesConversationOnAccountSwitch(t *testing.T) {
	a, _, _, bob, app := newMultiAccountTestApp(t)
	before := a.chatView.bindCx
	if before == nil || before.Disposed() {
		t.Fatal("first account has no live chat scope")
	}
	if !a.switchAccount(bob.ID) {
		t.Fatal("account switch failed")
	}
	app.Settle()
	if !before.Disposed() {
		t.Fatal("previous account's chat scope is still live")
	}
	if after := a.chatView.bindCx; after == nil || after.Disposed() {
		t.Fatal("new account has no live chat scope")
	}
}
