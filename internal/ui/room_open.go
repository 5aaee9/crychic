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

// roomOpenRequest is the room picked from the list while its timeline loads.
// UI thread only.
type roomOpenRequest struct {
	room *core.Signal[id.RoomID]
	hold *scopeTimer
	// loadFn replaces Service.EnsureRoomLoaded in tests.
	loadFn func(context.Context, id.RoomID)
}

func (r *roomOpenRequest) init(cx *core.Scope) {
	r.room = core.NewSignal[id.RoomID](cx, "")
	r.hold = newScopeTimer(cx)
}

// target returns the room being opened, or "".
func (r *roomOpenRequest) target() id.RoomID {
	if r.room == nil {
		return ""
	}
	return r.room.Get()
}

func (r *roomOpenRequest) targetUntracked() id.RoomID {
	if r.room == nil {
		return ""
	}
	return r.room.GetUntracked()
}

func (r *roomOpenRequest) begin(roomID id.RoomID, timeout func()) {
	r.hold.After(roomOpenHoldMax, timeout)
	r.room.Set(roomID)
}

func (r *roomOpenRequest) cancel() {
	if r.targetUntracked() != "" {
		r.hold.Cancel()
		r.room.Set("")
	}
}

// listSelectedRoom is the room the room list highlights: the room being
// opened, else the open room. An invite page owns the highlight while open,
// even though the room stays selected underneath to return to.
func (a *App) listSelectedRoom() id.RoomID {
	if a.selectedInvite != nil && a.selectedInvite.Get() != "" {
		return ""
	}
	if rid := a.roomOpen.target(); rid != "" {
		return rid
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
	if a.roomOpen.targetUntracked() == roomID {
		return
	}
	load := a.roomLoader()
	if load == nil || a.chatRootScope() == nil ||
		a.selectedInvite.GetUntracked() != "" || a.selectedRoom.GetUntracked() == roomID ||
		a.roomTimelineReady(roomID) {
		a.selectRoom(roomID)
		a.requestComposerFocus()
		return
	}
	a.prof.Record(uiprof.ActorUI, "room.open_hold", string(roomID), nil)
	a.roomOpen.begin(roomID, func() { a.finishOpenRoom("timeout") })
	go load(context.Background(), roomID)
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
		rid := a.roomOpen.target()
		if rid == "" {
			return
		}
		if a.roomTimelineReady(rid) {
			cx.Untrack(func() { a.finishOpenRoom("loaded") })
		}
	})
}

func (a *App) finishOpenRoom(reason string) {
	rid := a.roomOpen.targetUntracked()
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
	if a.composerFocus == nil || a.selectedRoom.GetUntracked() == "" || a.selectedRoomComposerHidden() {
		return
	}
	if a.mobilePlatform() {
		return
	}
	a.composerFocus.Update(func(n uint64) uint64 { return n + 1 })
}

// cancelOpenRoom drops the room being opened, as another navigation
// replaces it.
func (a *App) cancelOpenRoom() { a.roomOpen.cancel() }

func (a *App) roomLoader() func(context.Context, id.RoomID) {
	if a.roomOpen.loadFn != nil {
		return a.roomOpen.loadFn
	}
	if a.matrix != nil {
		return a.matrix.EnsureRoomLoaded
	}
	return nil
}

// roomTimelineReady reports whether rid's timeline holds enough to restore
// its reading position: chatMinHydrationMsgCount messages, or all it has.
func (a *App) roomTimelineReady(rid id.RoomID) bool {
	// The pending room is not the active timeline yet. Follow its loader's service notification.
	ready := a.store == nil
	withStore(a, a.observeService, func(st *state.Store) {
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
