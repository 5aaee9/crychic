// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestBackStackPriorityAndPredictiveBack(t *testing.T) {
	order := []backPriority{
		backPriorityModal, backPriorityPendingLoad, backPriorityDrawer,
		backPrioritySelection, backPriorityCallStage, backPriorityInvite,
		backPriorityThread, backPriorityJumpBack, backPriorityRoom,
	}
	var a App
	var handled []backPriority
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		for _, priority := range order {
			enabled := true
			higher := priority != backPriorityInvite && priority != backPriorityRoom
			a.ensureBackStack().Register(cx, priority, higher, func() bool { return enabled }, func() bool {
				enabled = false
				handled = append(handled, priority)
				return true
			})
		}
		return core.View{}
	})

	for index, want := range order {
		// An invite takes back ahead of the thread, but the covered thread
		// still prevents a predictive pop of the entire pane.
		if !a.canHandleBack(nil) || a.hasHigherPriorityBack(nil) != (want != backPriorityRoom) {
			t.Fatalf("wrong back availability at priority %d", want)
		}
		if len(handled) != index || !a.handleBack(nil) || len(handled) != index+1 || handled[index] != want {
			t.Fatalf("want one press at priority %d; handled %v", want, handled)
		}
	}
	if a.canHandleBack(nil) || a.hasHigherPriorityBack(nil) || a.handleBack(nil) {
		t.Fatal("exhausted stack claimed back")
	}
}

func TestBackStackLIFOAndScopeCleanup(t *testing.T) {
	var a App
	var first, middle, last *core.Scope
	var calls string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mount := func(name string, takes bool) *core.Scope {
			owner := cx.Child()
			owner.Run(func() {
				a.ensureBackStack().Register(owner, backPriorityDrawer, true, func() bool { return true }, func() bool {
					calls += name
					return takes
				})
			})
			return owner
		}
		first = mount("A", true)
		middle = mount("B", true)
		last = mount("C", false)
		return core.View{}
	})
	if !a.handleBack(nil) || calls != "CB" {
		t.Fatalf("newest handler declined: calls = %q, want CB", calls)
	}
	app.Post(func() { middle.Dispose() })
	app.Settle()
	calls = ""
	if !a.handleBack(nil) || calls != "CA" {
		t.Fatalf("after disposing middle scope: calls = %q, want CA", calls)
	}
	app.Post(func() {
		last.Dispose()
		first.Dispose()
	})
	app.Settle()
	if a.hasHigherPriorityBack(nil) || a.canHandleBack(nil) || a.handleBack(nil) || calls != "CA" {
		t.Fatal("disposed handlers still claimed back")
	}
}

func TestBackStackBeforeWorkspaceMount(t *testing.T) {
	var a App
	var root *core.Scope
	cancelled := false
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root = cx
		a.rawWidth = core.NewSignal[float32](cx, 390)
		a.activePane = core.NewSignal(cx, paneChat)
		a.selectedInvite = core.NewSignal[id.RoomID](cx, "!invite:example.org")
		a.selection = newMessageSelection(cx)
		a.toggleMessageSelection("$message")
		a.registerPendingLoad(func() { cancelled = true })
		return core.View{}
	})
	if !a.hasHigherPriorityBack(root) || !a.handleBack(root) || !cancelled || !a.hasSelectedMessages() {
		t.Fatal("pending load should cancel before selection")
	}
	if !a.hasHigherPriorityBack(root) || !a.handleBack(root) || a.hasSelectedMessages() {
		t.Fatal("selection should clear before leaving the invite")
	}
	if a.hasHigherPriorityBack(root) || !a.canHandleBack(root) {
		t.Fatal("invite alone should allow a predictive pane pop")
	}
	if !a.handleBack(root) || a.selectedInvite.Get() != "" || a.activePane.Get() != paneRooms || a.canHandleBack(root) {
		t.Fatal("closing the invite should hand back to Android")
	}
}

func TestBackStackDocksCallBeforeLeavingRoom(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	rid := a.selectedRoom.Get()
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{RoomID: rid, LocalMemberID: "alice", Phase: state.CallConnected})
	})
	app.Settle()
	if got := len(a.ensureBackStack().entries[backPriorityCallStage]); got != 1 {
		t.Fatalf("mounted call stage registered %d handlers, want 1", got)
	}
	app.Press("id:call-stage-expand")
	app.Settle()
	if !a.hasHigherPriorityBack(a.rootCx) {
		t.Fatal("expanded call should take back")
	}
	app.Back()
	app.Settle()
	if a.callStage.Get() != callStageDocked || a.selectedRoom.Get() != rid {
		t.Fatal("back should dock the call and keep the room open")
	}
	if a.hasHigherPriorityBack(a.rootCx) || !a.canHandleBack(a.rootCx) {
		t.Fatal("docked call should leave only room navigation")
	}
	app.Press("id:call-stage-collapse")
	app.Settle()
	if got := len(a.ensureBackStack().entries[backPriorityCallStage]); got != 0 {
		t.Fatalf("closed call stage retained %d handlers", got)
	}
}
