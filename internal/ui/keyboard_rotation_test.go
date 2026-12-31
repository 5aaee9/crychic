// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestComposerSelectionSurvivesRotationWhileKeyboardReturns(t *testing.T) {
	env := core.Environment{
		OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US",
		SafeArea:         core.Edges{Top: 47, Bottom: 34},
		KeyboardDuration: 250 * time.Millisecond,
	}
	a, app := newEmojiPanelTestApp(t, env, 390, 844)
	app.Press(composerEditorTextbox)
	env.KeyboardHeight = 336
	app.SetEnvironment(env)
	app.Type(composerEditorSel, "Meet Bob at noon")
	app.Settle()
	app.Select(composerEditorSel, 5, 8)
	app.Settle()

	app.Press("id:composer-emoji-button")
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Find("id:composer-emoji-panel")

	// Rotate before the system reports the returning keyboard's height.
	app.Press("id:composer-emoji-button")
	app.Resize(844, 390)
	env.SafeArea = core.Edges{Left: 47, Right: 47, Bottom: 21}
	env.KeyboardHeight = 194
	app.SetEnvironment(env)
	app.Advance(time.Second)
	if !composerInputFocused(app) {
		t.Fatal("composer lost focus while the keyboard returned in landscape")
	}
	app.Type(composerEditorSel, "Alice")
	app.Settle()
	if got := a.composer.markdown(); got != "Meet Alice at noon" {
		t.Fatalf("typing over the selection after rotation left %q", got)
	}
}

func TestRotationClosingEmojiPanelRestoresHistoryAnchor(t *testing.T) {
	const rid = id.RoomID("!history:example.org")
	env := mobileTestEnv()
	env.SafeArea = core.Edges{Top: 32, Bottom: 24}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "History"}
		s.Timelines[rid] = openTestMessages(rid, 80)
	})
	a.selectRoom(rid)
	app.Settle()
	_, content, viewport := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: (content - viewport) / 2})
	app.Settle()
	_, anchor, _, ok := a.chatView.TopPosition()
	if !ok || anchor == "" || a.chatView.IsFollowingBottom() {
		t.Fatal("expected a reading position in history")
	}

	app.Press("id:composer-emoji-button")
	app.Find("id:composer-emoji-panel")
	app.Resize(844, 390)
	app.Advance(time.Second)
	if app.Exists("id:composer-emoji-panel") {
		t.Fatal("emoji panel stayed open in the split layout")
	}
	app.Resize(390, 844)
	if _, got, _, ok := a.chatView.TopPosition(); !ok || got != anchor {
		t.Fatalf("top message after rotating back = %q, want %q", got, anchor)
	}
}
