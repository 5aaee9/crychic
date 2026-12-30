// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func newLeftRoomsTestApp(t *testing.T, seed func(*state.Store)) (*App, *state.Store, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			SyncStatus:  "ok",
		}
		if seed != nil {
			seed(s)
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 760))
	app.Advance(0)
	return a, st, app
}

func TestLeaveRoomDialogRespectsForgetCapability(t *testing.T) {
	const rid = id.RoomID("!general:example.org")
	var forced atomic.Bool
	var leftCalls, leaveForgetCalls atomic.Int32

	a, _, app := newLeftRoomsTestApp(t, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
	})
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{Loaded: true, ForgetForcedUponLeave: forced.Load()}
	}
	a.leaveRoomFn = func(context.Context, id.RoomID) error {
		leftCalls.Add(1)
		return nil
	}
	a.leaveAndForgetRoomFn = func(context.Context, id.RoomID) error {
		leaveForgetCalls.Add(1)
		return nil
	}

	// Default capability (false): opt-in switch shown, defaults to unchecked -> LeaveRoom.
	a.openLeaveRoom(rid)
	app.Settle()
	requireTexts(t, app, "Leave Room?", "Also forget room")
	app.Press("role:dialog >> role:button >> text:Leave Room")
	waitUntil(t, app, "leave completed", func() bool { return leftCalls.Load() == 1 && !a.hasModal("leave-room") })
	if leaveForgetCalls.Load() != 0 {
		t.Fatalf("expected LeaveRoom only, got LeaveAndForgetRoom=%d", leaveForgetCalls.Load())
	}

	// Toggling the switch on calls LeaveAndForgetRoom and cleans up UI state.
	a.selectRoom(rid)
	a.saveComposerDraft(composerTarget{Room: rid}, mxrich.MarkdownDraft("unsent draft"))
	a.openLeaveRoom(rid)
	app.Settle()
	app.Press("role:dialog >> role:switch")
	app.Settle()
	app.Press("role:dialog >> role:button >> text:Leave Room")
	waitUntil(t, app, "leave+forget completed", func() bool { return leaveForgetCalls.Load() == 1 && !a.hasModal("leave-room") })
	if a.selectedRoom.Get() != "" {
		t.Fatalf("selectedRoom = %q after leave+forget, want empty", a.selectedRoom.Get())
	}
	if !a.composerDraft(composerTarget{Room: rid}).IsEmpty() {
		t.Fatal("draft was not cleared after leave+forget")
	}

	// Capability true: hide switch, show auto-forget notice, call LeaveRoom (not LeaveAndForgetRoom).
	forced.Store(true)
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	a.openLeaveRoom(rid)
	app.Settle()
	if slices.Contains(app.Texts(), "Also forget room") {
		t.Fatal("opt-in forget switch must be hidden when m.forget_forced_upon_leave is true")
	}
	requireTexts(t, app, "This server forgets rooms automatically when you leave. History cannot be recovered.")
	app.Press("role:dialog >> role:button >> text:Leave Room")
	waitUntil(t, app, "forced auto-forget leave completed", func() bool { return leftCalls.Load() == 2 && !a.hasModal("leave-room") })
	if leaveForgetCalls.Load() != 1 {
		t.Fatalf("redundant LeaveAndForgetRoom call when server auto-forgets: %d", leaveForgetCalls.Load())
	}
}

func TestLeftRoomsSidebarReadOnlyBannerAndForgetFlow(t *testing.T) {
	const (
		activeID = id.RoomID("!active:example.org")
		leftID   = id.RoomID("!left:example.org")
		kickedID = id.RoomID("!kicked:example.org")
		bannedID = id.RoomID("!banned:example.org")
	)
	now := time.Now()
	var forgotID atomic.Value
	var rejoinedID atomic.Value

	a, st, app := newLeftRoomsTestApp(t, func(s *state.Store) {
		s.Rooms[activeID] = &state.Room{ID: activeID, Name: "Active Room"}
		s.LeftRooms[leftID] = &state.LeftRoom{
			Room:       state.Room{ID: leftID, Name: "Old Project", HistoryStart: state.HistoryReached},
			Membership: event.MembershipLeave,
			Sender:     "@alice:example.org",
			LeftAt:     now.Add(-time.Hour),
		}
		s.LeftRooms[kickedID] = &state.LeftRoom{
			Room:       state.Room{ID: kickedID, Name: "Kicked Room", HistoryStart: state.HistoryReached},
			Membership: event.MembershipLeave,
			Sender:     "@mod:example.org",
			Reason:     "cleanup",
			LeftAt:     now.Add(-2 * time.Hour),
		}
		s.LeftRooms[bannedID] = &state.LeftRoom{
			Room:       state.Room{ID: bannedID, Name: "Banned Room", HistoryStart: state.HistoryReached},
			Membership: event.MembershipBan,
			Sender:     "@admin:example.org",
			Reason:     "spam",
			LeftAt:     now.Add(-3 * time.Hour),
		}
		s.Timelines[leftID] = []*state.Message{{
			EventID:    "$m1",
			RoomID:     leftID,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    string(event.MsgText),
			Body:       "archived message",
			Timestamp:  now.Add(-2 * time.Hour),
		}}
		s.TimelineRev[leftID] = 1
	})
	a.forgetRoomFn = func(_ context.Context, rid id.RoomID) error {
		forgotID.Store(rid)
		st.WithLock(func(s *state.Store) {
			delete(s.LeftRooms, rid)
			delete(s.Timelines, rid)
		})
		a.NotifyStateChanged()
		return nil
	}
	a.joinRoomFn = func(_ context.Context, target string, _ []string) (id.RoomID, error) {
		rejoinedID.Store(id.RoomID(target))
		return id.RoomID(target), nil
	}

	// Collapsed by default in Home sidebar.
	requireTexts(t, app, "Left Rooms")
	if slices.Contains(app.Texts(), "Old Project") {
		t.Fatal("Left Rooms should start collapsed")
	}

	// Expand section and persist preference.
	app.Press("text:Left Rooms")
	app.Settle()
	if !a.accountPrefs().SpaceSection(string(state.SpaceIDHome)).LeftRoomsExpanded {
		t.Fatal("LeftRoomsExpanded pref not saved for Home")
	}
	requireTexts(t, app, "Old Project", "Kicked Room", "Banned Room", "Left", "Removed · cleanup", "Banned · spam")

	// Select left room -> history visible, composer hidden, read-only banner shown with Rejoin & Forget.
	app.Press("text:Old Project")
	app.Settle()
	requireTexts(t, app, "archived message", "You left this room", "Rejoin", "Forget Room")

	// Verify message menu disables write actions in left rooms.
	var leftMsg *state.Message
	st.WithRLock(func(s *state.Store) { leftMsg = s.Timelines[leftID][0] })
	sections := resolveMessageMenuSections(a.buildMessageMenuSections(messageMenuTarget{
		Kind:    messageMenuText,
		Message: func() *state.Message { return leftMsg },
	}))
	for _, sec := range sections {
		for _, entry := range sec.Entries {
			for _, id := range []string{entry.Action.ID, entry.Primary.ID, entry.Secondary.ID} {
				switch id {
				case "reply", "reply-in-thread", "edit", "delete", "pin", "report":
					t.Fatalf("write action %q should be hidden in left room", id)
				}
			}
		}
	}

	// Rejoin works from the banner.
	app.Press("id:left-room-banner >> text:Rejoin")
	waitUntil(t, app, "rejoin completed", func() bool { v, _ := rejoinedID.Load().(id.RoomID); return v == leftID })

	// Switch to banned room -> banned banner with actor + reason, no Rejoin button.
	app.Press("text:Banned Room")
	app.Settle()
	requireTexts(t, app, "You were banned by @admin:example.org", "Reason: spam")
	if len(app.Query("id:left-room-banner >> text:Rejoin")) != 0 {
		t.Fatal("banned room must not offer Rejoin")
	}

	// Forget from banner opens confirmation dialog; confirming calls ForgetRoom and clears selection.
	app.Press("id:left-room-banner >> text:Forget Room")
	app.Settle()
	requireTexts(t, app, "Forget Room?")
	app.Press("role:dialog >> role:button >> text:Forget Room")
	waitUntil(t, app, "forget completed", func() bool {
		v, _ := forgotID.Load().(id.RoomID)
		return v == bannedID && a.selectedRoom.Get() == ""
	})
}

func TestLeavingSelectedSpaceReturnsHome(t *testing.T) {
	const space = id.RoomID("!space:example.org")
	a, st, app := newLeftRoomsTestApp(t, func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Guild", IsSpace: true}
	})
	a.selectSpace(space)
	app.Advance(0)

	st.WithLock(func(s *state.Store) {
		delete(s.Rooms, space)
		s.LeftRooms[space] = &state.LeftRoom{Room: state.Room{ID: space, Name: "Guild", IsSpace: true}}
		s.RebuildSpacesLocked()
	})
	a.syncUIOnStateChange()
	app.Advance(0)

	if got := a.selectedSpace.Get(); got != state.SpaceIDHome {
		t.Fatalf("selectedSpace = %q, want home", got)
	}
}
