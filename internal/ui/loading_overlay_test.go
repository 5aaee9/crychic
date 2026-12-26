// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func TestFloatingJumpLoadingOverlayCancelAndBackdrop(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 80, 600, 600, nil)

	cancelled := make(chan struct{}, 2)
	a.chatView.focusMessageFn = func(ctx context.Context, _ id.RoomID, target id.EventID) (id.EventID, error) {
		<-ctx.Done()
		cancelled <- struct{}{}
		return "", ctx.Err()
	}

	// 1. Pinned message jump shows "Loading pinned message…" after indicatorDelay and Cancel stops it.
	a.chatView.JumpToMessageWithSource(rid, "$slow-pin", "", jumpSourcePinned)
	app.Advance(0)
	if len(app.Query("id:chat-jump-loading")) != 0 {
		t.Fatal("loading overlay should not appear before indicatorDelay")
	}

	app.Advance(indicatorDelay + 20*time.Millisecond)
	if len(app.Query("id:chat-jump-loading")) == 0 {
		t.Fatal("expected floating loading card after indicatorDelay")
	}
	if len(app.Query("text:Loading pinned message…")) == 0 {
		t.Fatal("expected source-specific pinned loading label")
	}

	// Pressing inside the card keeps it open.
	app.Press("id:chat-jump-loading")
	app.Advance(0)
	if len(app.Query("id:chat-jump-loading")) == 0 {
		t.Fatal("pressing inside loading card should not cancel it")
	}

	// Pressing Cancel cancels the context and dismisses the card.
	app.Press("id:chat-jump-loading-cancel")
	app.Advance(0)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected Cancel button to cancel in-flight /context request")
	}
	if len(app.Query("id:chat-jump-loading")) != 0 {
		t.Fatal("expected loading card to dismiss after Cancel")
	}

	// 2. Reply jump shows "Loading reply…" and pressing outside (backdrop) cancels it.
	a.chatView.JumpToMessageWithSource(rid, "$slow-reply", "", jumpSourceReply)
	app.Advance(indicatorDelay + 20*time.Millisecond)
	if len(app.Query("text:Loading reply…")) == 0 {
		t.Fatal("expected source-specific reply loading label")
	}
	app.Press("id:chat-jump-loading-backdrop")
	app.Advance(0)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected outside press to cancel in-flight /context request")
	}
	if len(app.Query("id:chat-jump-loading")) != 0 {
		t.Fatal("expected loading card to dismiss after outside press")
	}
}
