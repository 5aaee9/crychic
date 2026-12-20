// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
	"crychic/internal/uiprof"
)

// roomOpenHoldMax bounds how long the open room stays on screen while the
// room picked from the list loads. It stays below human reaction time, so
// input after a pick never lands on the room being left.
const roomOpenHoldMax = 100 * time.Millisecond

// listSelectedRoom is the room the room list highlights: the room being
// opened, else the open room. An invite page owns the highlight while open,
// even though the room stays selected underneath to return to.
func (a *App) listSelectedRoom() id.RoomID {
	if a.selectedInvite != nil && a.selectedInvite.Get() != "" {
		return ""
	}
	if a.pendingRoom != nil {
		if rid := a.pendingRoom.Get(); rid != "" {
			return rid
		}
	}
	rid := a.selectedRoom.Get()
	if p := a.previewFor(rid); p != nil && p.details.Get().ID != "" {
		return p.details.Get().ID
	}
	return rid
}

// openRoom opens roomID picked from the room list. While its timeline is
// not in memory, the list highlights roomID at once and the chat pane keeps
// the open room until the timeline loads or roomOpenHoldMax passes, so the
// pane never shows an empty timeline that the loaded one replaces a frame
// later.
func (a *App) openRoom(roomID id.RoomID) {
	if a.pendingRoom != nil && a.pendingRoom.GetUntracked() == roomID {
		return
	}
	load := a.roomLoader()
	cx := a.chatRootScope()
	if load == nil || cx == nil || a.pendingRoom == nil ||
		a.selectedInvite.GetUntracked() != "" || a.selectedRoom.GetUntracked() == roomID ||
		a.roomTimelineReady(roomID) {
		a.selectRoom(roomID)
		a.requestComposerFocus()
		return
	}
	a.prof.Record(uiprof.ActorUI, "room.open_hold", string(roomID), nil)
	a.roomOpenSeq++
	seq := a.roomOpenSeq
	a.pendingRoom.Set(roomID)
	go load(context.Background(), roomID)
	cx.AfterFunc(roomOpenHoldMax, func() {
		if a.roomOpenSeq == seq {
			a.finishOpenRoom("timeout")
		}
	})
}

// openUpgradeRoom follows a room upgrade, either way, to rep: the
// replacement room or the predecessor. A room the user is in, or has left,
// opens as usual and an invite opens its invite page. Any other room opens as
// a preview whose summary and join go through via, the server of whoever
// sent the upgrade's event, since the user's server may not be in it.
func (a *App) openUpgradeRoom(cx *core.Scope, rep id.RoomID, via []string) {
	if rep == "" {
		return
	}
	a.openUnjoinedTarget(cx, string(rep), via)
}

// bindRoomOpen opens the room being opened once its timeline is in memory.
func (a *App) bindRoomOpen(cx *core.Scope) {
	cx.Effect(func() {
		rid := a.pendingRoom.Get()
		_ = a.rev.Get()
		if rid != "" && a.roomTimelineReady(rid) {
			cx.Untrack(func() { a.finishOpenRoom("loaded") })
		}
	})
}

func (a *App) finishOpenRoom(reason string) {
	rid := a.pendingRoom.GetUntracked()
	if rid == "" {
		return
	}
	a.prof.Record(uiprof.ActorUI, "room.open_release", string(rid), map[string]any{"reason": reason})
	a.selectRoom(rid)
	a.requestComposerFocus()
}

// requestComposerFocus focuses the main composer input once the selected room
// is shown, so picking a room from the sidebar lets the user type right away.
// Mobile soft keyboards open on text focus, so opening a room there keeps the
// composer unfocused until the user taps it.
func (a *App) requestComposerFocus() {
	if a.composerFocus == nil || a.selectedRoom.GetUntracked() == "" || a.isSelectedRoomReadOnly() {
		return
	}
	if cx := a.chatRootScope(); cx != nil {
		switch cx.Env().OS() {
		case core.OSAndroid, core.OSIOS:
			return
		}
	}
	a.composerFocus.Update(func(n uint64) uint64 { return n + 1 })
}

// cancelOpenRoom drops the room being opened, as another navigation
// replaces it.
func (a *App) cancelOpenRoom() {
	a.roomOpenSeq++
	if a.pendingRoom != nil && a.pendingRoom.GetUntracked() != "" {
		a.pendingRoom.Set("")
	}
}

func (a *App) roomLoader() func(context.Context, id.RoomID) {
	if a.loadRoomFn != nil {
		return a.loadRoomFn
	}
	if a.matrix != nil {
		return a.matrix.EnsureRoomLoaded
	}
	return nil
}

// roomTimelineReady reports whether rid's timeline holds enough to restore
// its reading position: chatMinHydrationMsgCount messages, or all it has.
func (a *App) roomTimelineReady(rid id.RoomID) bool {
	if a.store == nil {
		return true
	}
	ready := false
	a.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[rid]) >= chatMinHydrationMsgCount {
			ready = true
			return
		}
		if r := st.TimelineRoomLocked(rid); r != nil {
			ready = r.HistoryStart == state.HistoryReached && !r.LoadingOlder
		}
	})
	return ready
}
