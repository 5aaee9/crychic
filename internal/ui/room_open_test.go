// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

const (
	openTestOpen  = id.RoomID("!open:example.org")
	openTestReady = id.RoomID("!ready:example.org")
	openTestCold  = id.RoomID("!cold:example.org")
)

func openTestMessages(rid id.RoomID, n int) []*state.Message {
	msgs := make([]*state.Message, n)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID: id.EventID(fmt.Sprintf("$%s-%d", rid, i)), RoomID: rid,
			Sender: "@bob:example.org", SenderName: "Bob", Body: "hi",
			Timestamp: time.Unix(1_700_000_000+int64(i), 0),
		}
	}
	return msgs
}

// newRoomOpenTestApp opens openTestOpen with openTestReady in memory and
// openTestCold not loaded, reporting each load the app starts.
func newRoomOpenTestApp(t *testing.T) (*App, *state.Store, *nsgotest.App, chan id.RoomID) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		for rid, name := range map[id.RoomID]string{openTestOpen: "Open", openTestReady: "Ready", openTestCold: "Cold"} {
			s.Rooms[rid] = &state.Room{ID: rid, Name: name}
		}
		s.Timelines[openTestOpen] = openTestMessages(openTestOpen, chatMinHydrationMsgCount)
		s.Timelines[openTestReady] = openTestMessages(openTestReady, chatMinHydrationMsgCount)
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(openTestOpen)
	loads := make(chan id.RoomID, 8)
	a.loadRoomFn = func(_ context.Context, rid id.RoomID) { loads <- rid }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	return a, st, app, loads
}

func pressSidebarRoom(app *nsgotest.App, name string) {
	app.Press("id:room-sidebar-list >> text:" + name)
	app.Advance(0)
}

func requireComposerFocused(t *testing.T, app *nsgotest.App, room string) {
	t.Helper()
	app.Advance(0)
	if input := app.Find("text:Message " + room); !input.Focused {
		t.Fatalf("composer input for %q is not focused", room)
	}
}

func TestOpenLoadedRoomSwitchesAtOnce(t *testing.T) {
	a, _, app, loads := newRoomOpenTestApp(t)
	pressSidebarRoom(app, "Ready")
	if got := a.selectedRoom.Get(); got != openTestReady {
		t.Fatalf("selectedRoom = %q, want %q", got, openTestReady)
	}
	if got := a.pendingRoom.Get(); got != "" {
		t.Fatalf("pendingRoom = %q, want none", got)
	}
	requireComposerFocused(t, app, "Ready")
	select {
	case rid := <-loads:
		t.Fatalf("held a loaded room while loading %q", rid)
	default:
	}
}

func TestOpenColdRoomHoldsUntilLoaded(t *testing.T) {
	a, st, app, loads := newRoomOpenTestApp(t)
	pressSidebarRoom(app, "Cold")
	if got := a.selectedRoom.Get(); got != openTestOpen {
		t.Fatalf("selectedRoom = %q while loading, want %q kept", got, openTestOpen)
	}
	if got := a.listSelectedRoom(); got != openTestCold {
		t.Fatalf("list highlights %q while loading, want %q", got, openTestCold)
	}
	if got := <-loads; got != openTestCold {
		t.Fatalf("loaded %q, want %q", got, openTestCold)
	}
	st.WithLock(func(s *state.Store) {
		s.Timelines[openTestCold] = openTestMessages(openTestCold, chatMinHydrationMsgCount)
	})
	a.NotifyStateChanged()
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != openTestCold {
		t.Fatalf("selectedRoom = %q after load, want %q", got, openTestCold)
	}
	if got := a.pendingRoom.Get(); got != "" {
		t.Fatalf("pendingRoom = %q after load, want none", got)
	}
	requireComposerFocused(t, app, "Cold")
}

func TestOpenColdRoomSwitchesAfterHoldLimit(t *testing.T) {
	a, _, app, _ := newRoomOpenTestApp(t)
	pressSidebarRoom(app, "Cold")
	app.Advance(roomOpenHoldMax - time.Millisecond)
	if got := a.selectedRoom.Get(); got != openTestOpen {
		t.Fatalf("selectedRoom = %q before the limit, want %q kept", got, openTestOpen)
	}
	app.Advance(time.Millisecond)
	if got := a.selectedRoom.Get(); got != openTestCold {
		t.Fatalf("selectedRoom = %q at the limit, want %q", got, openTestCold)
	}
	requireComposerFocused(t, app, "Cold")
}

func TestOpenRoomLaterPickWins(t *testing.T) {
	a, st, app, _ := newRoomOpenTestApp(t)
	pressSidebarRoom(app, "Cold")
	pressSidebarRoom(app, "Ready")
	if got := a.selectedRoom.Get(); got != openTestReady {
		t.Fatalf("selectedRoom = %q, want %q", got, openTestReady)
	}
	st.WithLock(func(s *state.Store) {
		s.Timelines[openTestCold] = openTestMessages(openTestCold, chatMinHydrationMsgCount)
	})
	a.NotifyStateChanged()
	app.Advance(roomOpenHoldMax)
	if got := a.selectedRoom.Get(); got != openTestReady {
		t.Fatalf("selectedRoom = %q after the replaced load, want %q", got, openTestReady)
	}
}
