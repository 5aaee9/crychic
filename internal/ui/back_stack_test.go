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

func TestBackStackVisibleRoomListDoesNotPopRetainedRoom(t *testing.T) {
	const room = id.RoomID("!lobby:example.org")
	const invite = id.RoomID("!invite:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "Lobby"}
		s.Invites[invite] = state.Invite{RoomID: invite, Name: "Book Club"}
	})
	a.selectRoom(room)
	app.Settle()
	a.selectInvite(invite)
	app.Settle()
	app.Back()
	app.Settle()
	if a.activePane.Get() != paneRooms || a.selectedRoom.Get() != room || a.canHandleBack(a.rootCx) {
		t.Fatal("the retained room should not take Back on the room list")
	}
}

func TestBackStackPeelsOneLayerAtATime(t *testing.T) {
	a, app, _, room, msgs := newJumpBackTestApp(t, 80, 500, 600, nil)
	a.jumpToMessageFrom(room, msgs[5].EventID, msgs[75].EventID)
	app.Settle()
	a.openThread(room, msgs[5].EventID)
	app.Settle()
	a.toggleMessageSelection(msgs[5].EventID)
	app.Settle()
	for _, step := range []struct {
		name string
		open func() bool
	}{
		{"selection", a.hasSelectedMessages},
		{"thread", a.threadPageOpen},
		{"jump", a.chatView.CanJumpBack},
		{"room", func() bool { return a.selectedRoom.Get() == room }},
	} {
		if !step.open() || !a.canHandleBack(a.rootCx) {
			t.Fatalf("%s not available before Back", step.name)
		}
		app.Back()
		app.Settle()
		if step.open() {
			t.Fatalf("Back did not clear %s", step.name)
		}
	}
}

func TestBackStackBeforeWorkspaceMount(t *testing.T) {
	var a App
	var root *core.Scope
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root = cx
		a.rawWidth = core.NewSignal[float32](cx, 390)
		a.activePane = core.NewSignal(cx, paneChat)
		a.selectedInvite = core.NewSignal[id.RoomID](cx, "!invite:example.org")
		a.selection = newMessageSelection(cx)
		a.toggleMessageSelection("$message")
		return core.View{}
	})
	if a.resolveBack(root).preview == previewPane || !a.handleBack(root) || a.hasSelectedMessages() {
		t.Fatal("selection should clear before leaving the invite")
	}
	if a.resolveBack(root).preview != previewPane {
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
	app.Press("id:call-stage-expand")
	app.Settle()
	if a.resolveBack(a.rootCx).preview == previewPane {
		t.Fatal("expanded call should take back")
	}
	app.Back()
	app.Settle()
	if a.callStage.Get() != callStageDocked || a.selectedRoom.Get() != rid {
		t.Fatal("back should dock the call and keep the room open")
	}
	if a.resolveBack(a.rootCx).preview != previewPane {
		t.Fatal("docked call should leave only room navigation")
	}
	app.Press("id:call-stage-collapse")
	app.Settle()
	if a.resolveBack(a.rootCx).preview != previewPane {
		t.Fatal("collapsed call still takes back")
	}
}
