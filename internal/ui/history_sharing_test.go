// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"sync"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

type fakeHistorySharing struct {
	mu    sync.Mutex
	rooms map[id.RoomID]matrix.HistorySharing
}

func (f *fakeHistorySharing) get(roomID id.RoomID) matrix.HistorySharing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rooms[roomID]
}

func (f *fakeHistorySharing) set(a *App, roomID id.RoomID, hs matrix.HistorySharing) {
	f.mu.Lock()
	f.rooms[roomID] = hs
	f.mu.Unlock()
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func TestComposerHistorySharingHint(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	fake := &fakeHistorySharing{rooms: map[id.RoomID]matrix.HistorySharing{}}
	a.historySharingFn = fake.get
	shown := func() bool { return len(app.QueryMounted("id:composer-history-sharing")) != 0 }

	fake.set(a, "!r1:example.org", matrix.HistorySharing{})
	app.Settle()
	if shown() {
		t.Fatal("hint shown in a room that does not share history")
	}

	fake.set(a, "!r1:example.org", matrix.HistorySharing{Shared: true, EventID: "$v1"})
	app.Settle()
	if !shown() {
		t.Fatal("hint missing in a room that shares history")
	}
	requireTexts(t, app, "Messages you send here may be shared with people invited later")

	app.Press("id:composer-history-sharing-dismiss")
	app.Settle()
	if shown() {
		t.Fatal("hint stayed after dismissing it")
	}

	// A new history visibility event brings the hint back.
	fake.set(a, "!r1:example.org", matrix.HistorySharing{Shared: true, EventID: "$v2"})
	app.Settle()
	if !shown() {
		t.Fatal("hint missing after history visibility changed")
	}

	// Dismissing is per room.
	app.Press("id:composer-history-sharing-dismiss")
	fake.set(a, "!r2:example.org", matrix.HistorySharing{Shared: true, EventID: "$w1"})
	a.selectedRoom.Set("!r2:example.org")
	app.Settle()
	if !shown() {
		t.Fatal("dismissing in one room hid the hint in another")
	}
}

func TestInviteDialogHistorySharingHint(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	fake := &fakeHistorySharing{rooms: map[id.RoomID]matrix.HistorySharing{
		"!r1:example.org": {Shared: true, EventID: "$v1"},
	}}
	a.historySharingFn = fake.get
	const hint = "They may be able to read earlier messages in this room"

	a.openInviteDialog("!r1:example.org")
	app.Settle()
	requireTexts(t, app, "Invite to Room", hint)

	a.inviteRoomTarget.Set("")
	app.Settle()
	a.openInviteDialog("!r2:example.org")
	app.Settle()
	requireTexts(t, app, "Invite to Room")
	if slices.Contains(app.Texts(), hint) {
		t.Fatal("invite hint shown for a room that does not share history")
	}
}

func TestKnockRequestsHistorySharingHint(t *testing.T) {
	const hint = "People you approve may be able to read earlier messages in this room"
	shared := func(id.RoomID) matrix.HistorySharing { return matrix.HistorySharing{Shared: true} }

	a, app, _ := newKnockModeratorTestApp(t, matrix.RoomModerationCaps{OwnPowerLevel: 100, CanInvite: true, CanKick: true})
	a.historySharingFn = shared
	a.openKnockRequestsDialog("!r1:example.org")
	app.Advance(0)
	requireTexts(t, app, "Requests to Join", hint)

	// Someone who can only deny invites nobody.
	a, app, _ = newKnockModeratorTestApp(t, matrix.RoomModerationCaps{OwnPowerLevel: 100, CanKick: true})
	a.historySharingFn = shared
	a.openKnockRequestsDialog("!r1:example.org")
	app.Advance(0)
	requireTexts(t, app, "Requests to Join")
	if slices.Contains(app.Texts(), hint) {
		t.Fatal("hint shown to someone who cannot approve")
	}
}
