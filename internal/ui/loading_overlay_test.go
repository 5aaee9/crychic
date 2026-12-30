// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func startPendingJump(t *testing.T, a *App) {
	t.Helper()
	a.chatView.focusMessageFn = func(ctx context.Context, _ id.RoomID, _ id.EventID) (id.EventID, error) {
		select {
		case <-ctx.Done():
		case <-t.Context().Done():
		}
		return "", ctx.Err()
	}
	a.chatView.JumpToMessageWithSource(a.selectedRoom.Get(), "$slow", "", jumpSourcePinned)
	if !a.chatView.IsJumpLoading() {
		t.Fatal("expected an in-flight jump")
	}
}

func TestFloatingJumpLoadingOverlayCancelAndBackdrop(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 80, 600, 600, nil)

	cancelled := make(chan struct{}, 2)
	a.chatView.focusMessageFn = func(ctx context.Context, _ id.RoomID, target id.EventID) (id.EventID, error) {
		<-ctx.Done()
		cancelled <- struct{}{}
		return "", ctx.Err()
	}

	// 1. Pinned message jump stays hidden before loadingOverlayDelay, then
	// shows "Loading pinned message…" and Cancel stops & fades it out.
	a.chatView.JumpToMessageWithSource(rid, "$slow-pin", "", jumpSourcePinned)
	app.Advance(loadingOverlayDelay - 50*time.Millisecond)
	if len(app.Query("id:chat-jump-loading")) != 0 {
		t.Fatal("loading overlay should not appear before loadingOverlayDelay")
	}

	app.Advance(60 * time.Millisecond)
	app.Advance(floatingPillMotion().enterDur)
	if len(app.Query("id:chat-jump-loading")) == 0 {
		t.Fatal("expected floating loading card after loadingOverlayDelay")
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

	// Pressing Cancel cancels the context and dismisses the card after exit animation.
	app.Press("id:chat-jump-loading-cancel")
	app.Advance(floatingPillMotion().exitDur + 20*time.Millisecond)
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
	app.Advance(loadingOverlayDelay + 20*time.Millisecond)
	app.Advance(floatingPillMotion().enterDur)
	if len(app.Query("text:Loading reply…")) == 0 {
		t.Fatal("expected source-specific reply loading label")
	}
	app.Press("id:chat-jump-loading-backdrop")
	app.Advance(floatingPillMotion().exitDur + 20*time.Millisecond)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected outside press to cancel in-flight /context request")
	}
	if len(app.Query("id:chat-jump-loading")) != 0 {
		t.Fatal("expected loading card to dismiss after outside press")
	}

	// 3. System Back during the pre-delay window cancels the pending
	// load immediately without falling through to leaving the room.
	a.chatView.JumpToMessageWithSource(rid, "$slow-back", "", jumpSourcePinned)
	app.Advance(50 * time.Millisecond)
	app.Back()
	app.Advance(0)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected system Back before loadingOverlayDelay to cancel in-flight load")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatalf("system Back while load was pending left room: selectedRoom=%q, want %q", a.selectedRoom.Get(), rid)
	}
}

func TestRoomEnterLoadingOverlayWaitsForRoomDelayWhenBlank(t *testing.T) {
	a, app, st, rid, _ := newJumpBackTestApp(t, 20, 600, 600, nil)

	// Already-restored room with messages must not show the restore spinner.
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("restore loading overlay should not show when timeline is already visible")
	}

	// Switching to a room with no hydrated messages yet (blank background before
	// the delayed empty state appears) shows the spinner after the room delay,
	// sooner than other loads.
	emptyRoom := id.RoomID("!hydrating:example.org")
	st.WithLock(func(s *state.Store) {
		s.Rooms[emptyRoom] = &state.Room{ID: emptyRoom, Name: "Hydrating"}
	})
	a.selectRoom(emptyRoom)
	app.Advance(loadingOverlayRoomDelay - 20*time.Millisecond)
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("restore loading overlay should wait for loadingOverlayRoomDelay")
	}
	app.Advance(30 * time.Millisecond)
	if len(app.Query("id:chat-restore-loading")) == 0 {
		t.Fatal("expected restore loading overlay after loadingOverlayRoomDelay on blank hydrating room")
	}

	// Once the delayed empty state appears, the restore spinner dismisses.
	app.Advance(indicatorDelay + floatingPillMotion().exitDur + 50*time.Millisecond)
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("expected restore loading overlay to dismiss once empty state appears")
	}

	// Returning to the populated room while restoring (Opacity: 0 blank timeline)
	// shows the spinner after the room delay, and hides once restored.
	a.chatView.mu.Lock()
	a.chatView.restored = false
	a.chatView.mu.Unlock()
	a.chatView.restoredSig.Set(false)
	a.selectRoom(rid)
	app.Advance(0)
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("restore loading overlay should not flash before loadingOverlayRoomDelay")
	}
	app.Advance(loadingOverlayRoomDelay + 10*time.Millisecond)
	if !a.chatView.IsRestoredSig() && len(app.Query("id:chat-restore-loading")) == 0 {
		t.Fatal("expected restore loading overlay while timeline is hidden (not restored)")
	}
	a.chatView.restoredSig.Set(true)
	app.Advance(floatingPillMotion().exitDur + 20*time.Millisecond)
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("expected restore loading overlay to dismiss once restored")
	}
}

func TestRoomEnterLoadingOverlaySkipsFastRestore(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 20, 600, 600, nil)

	// A room that restores within a few frames never shows the card.
	a.chatView.mu.Lock()
	a.chatView.restored = false
	a.chatView.mu.Unlock()
	a.chatView.restoredSig.Set(false)
	a.selectRoom(rid)
	app.Advance(loadingOverlayRoomDelay / 2)
	a.chatView.restoredSig.Set(true)
	app.Advance(loadingOverlayRoomDelay + floatingPillMotion().enterDur)
	if len(app.Query("id:chat-restore-loading")) != 0 {
		t.Fatal("restore loading overlay should not show for a restore faster than loadingOverlayRoomDelay")
	}
}

func TestLoadingDelayDurations(t *testing.T) {
	if got := loadingDelayAction.duration(); got != 300*time.Millisecond {
		t.Fatalf("action loading delay = %v, want 300ms", got)
	}
	if got := loadingDelayRoom.duration(); got != 100*time.Millisecond {
		t.Fatalf("room loading delay = %v, want 100ms", got)
	}
	var zero loadingDelay
	if zero != loadingDelayAction {
		t.Fatal("zero loadingDelay must be the action delay")
	}
}
