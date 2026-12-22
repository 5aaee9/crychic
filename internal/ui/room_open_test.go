// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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
	return newRoomOpenTestAppWith(t)
}

func newRoomOpenTestAppWith(t *testing.T, opts ...nsgotest.Option) (*App, *state.Store, *nsgotest.App, chan id.RoomID) {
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
	a.roomOpen.loadFn = func(_ context.Context, rid id.RoomID) { loads <- rid }
	app := nsgotest.Start(t, a.Root, append([]nsgotest.Option{nsgotest.Size(1200, 720)}, opts...)...)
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

func TestOpenRoomOnMobileDoesNotAutoFocusComposer(t *testing.T) {
	for _, os := range []core.OS{core.OSAndroid, core.OSIOS} {
		t.Run(string(os), func(t *testing.T) {
			a, _, app, loads := newRoomOpenTestAppWith(t, nsgotest.Environment(core.Environment{OS: os}))
			pressSidebarRoom(app, "Ready")
			if got := a.selectedRoom.Get(); got != openTestReady {
				t.Fatalf("selectedRoom = %q, want %q", got, openTestReady)
			}
			app.Advance(0)
			if input := app.Find("text:Message Ready"); input.Focused {
				t.Fatalf("composer input for %q is focused on %s; opening a room must not open the keyboard", "Ready", os)
			}
			pressSidebarRoom(app, "Cold")
			if got := <-loads; got != openTestCold {
				t.Fatalf("loaded %q, want %q", got, openTestCold)
			}
			app.Advance(roomOpenHoldMax)
			app.Advance(0)
			if input := app.Find("text:Message Cold"); input.Focused {
				t.Fatalf("composer input for %q is focused on %s; opening a loading room must not open the keyboard", "Cold", os)
			}
		})
	}
}

func TestComposerBottomPaddingIsZeroOnMobile(t *testing.T) {
	_, _, desktopApp, _ := newRoomOpenTestApp(t)
	desktopApp.Advance(0)
	desktopH := desktopApp.Find("id:chat-composer").Frame.Size.Height
	for _, os := range []core.OS{core.OSAndroid, core.OSIOS} {
		t.Run(string(os), func(t *testing.T) {
			_, _, mobileApp, _ := newRoomOpenTestAppWith(t, nsgotest.Environment(core.Environment{OS: os}))
			mobileApp.Advance(0)
			if got, want := mobileApp.Find("id:chat-composer").Frame.Size.Height, desktopH-16; got != want {
				t.Errorf("composer height on %s = %v, want desktop %v less 16pt bottom padding = %v", os, got, desktopH, want)
			}
		})
	}
}

func TestMobileComposerLeavesEightPointGapAboveKeyboard(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, SafeArea: core.Edges{Bottom: 24}}
	_, _, app, _ := newRoomOpenTestAppWith(t, nsgotest.Environment(env))
	app.Advance(0)
	hidden := app.Find("id:chat-composer").Frame.Size.Height
	app.LayoutAnimation = nil
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Advance(0)
	shown := app.Find("id:chat-composer").Frame.Size.Height
	if got, want := shown-hidden, core.Points(300-24+8); got != want {
		t.Fatalf("composer grew by %v with a 300pt keyboard and 24pt bottom safe area, want %v with the 8pt keyboard gap", got, want)
	}
}

func TestOpenLoadedRoomSwitchesAtOnce(t *testing.T) {
	a, _, app, loads := newRoomOpenTestApp(t)
	pressSidebarRoom(app, "Ready")
	if got := a.selectedRoom.Get(); got != openTestReady {
		t.Fatalf("selectedRoom = %q, want %q", got, openTestReady)
	}
	if got := a.roomOpen.target(); got != "" {
		t.Fatalf("room being opened = %q, want none", got)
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
	if got := a.roomOpen.target(); got != "" {
		t.Fatalf("room being opened = %q after load, want none", got)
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

func TestOpenColdRoomOfLeftAccountNeverOpens(t *testing.T) {
	const alpha, beta = id.RoomID("!alpha:example.org"), id.RoomID("!beta:example.org")
	a, _, alice, bob, drv := newMultiAccountTestApp(t)
	a.roomOpen.loadFn = func(context.Context, id.RoomID) {}
	// Opened from the root, as a notification does, so the timeout outlives
	// Alice's room list.
	drv.Post(func() { a.openRoom(alpha) })
	drv.Advance(roomOpenHoldMax / 2)
	if got := a.roomOpen.target(); got != alpha {
		t.Fatalf("room being opened = %q, want %q", got, alpha)
	}

	// Bob is in the room too, with its timeline in memory.
	bob.Store.WithLock(func(s *state.Store) {
		s.Rooms[alpha] = &state.Room{ID: alpha, Name: "Alpha Room"}
		s.Timelines[alpha] = openTestMessages(alpha, chatMinHydrationMsgCount)
	})
	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	alice.Store.WithLock(func(s *state.Store) {
		s.Timelines[alpha] = openTestMessages(alpha, chatMinHydrationMsgCount)
	})
	a.NotifyStateChanged()
	drv.Advance(0)
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("selectedRoom = %q after Alice's room loaded, want none for Bob", got)
	}

	// Alice's timeout passes while Bob's own pick is still held.
	drv.Press("text:Beta Room")
	drv.Advance(roomOpenHoldMax - time.Millisecond)
	if got, opening := a.selectedRoom.Get(), a.roomOpen.target(); got != "" || opening != beta {
		t.Fatalf("selectedRoom = %q, room being opened = %q, want %q still held", got, opening, beta)
	}
	drv.Advance(time.Millisecond)
	if got := a.selectedRoom.Get(); got != beta {
		t.Fatalf("selectedRoom = %q at the limit, want %q", got, beta)
	}
}
