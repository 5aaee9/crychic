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

func unreadTestMessages(rid id.RoomID, prefix string, t0 time.Time, from, to int) []*state.Message {
	msgs := make([]*state.Message, 0, to-from)
	for i := from; i < to; i++ {
		msgs = append(msgs, &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$%s%d", prefix, i)),
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  t0.Add(time.Duration(i) * time.Minute),
			Body:       fmt.Sprintf("%s %d", prefix, i),
		})
	}
	return msgs
}

func TestUnreadDividerPlacement(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raw := unreadTestMessages(rid, "m", t0, 0, 6)
	for i := range raw {
		raw[i].Timestamp = t0.Add(time.Duration(i) * 10 * time.Second)
	}
	tests := []struct {
		name    string
		divider chatUnreadDivider
		more    bool
		want    int
	}{
		{"after event", chatUnreadDivider{AfterID: "$m2"}, true, 3},
		{"after time when event is missing", chatUnreadDivider{AfterID: "$gone", AfterTS: t0.Add(25 * time.Second)}, true, 3},
		{"above window with older history", chatUnreadDivider{AfterTS: t0.Add(-time.Minute)}, true, -1},
		{"above window at room start", chatUnreadDivider{AfterTS: t0.Add(-time.Minute)}, false, 0},
		{"nothing below", chatUnreadDivider{AfterID: "$m5"}, true, -1},
		{"none", chatUnreadDivider{}, true, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, HasMoreOlder: tt.more, UnreadDivider: tt.divider})
			if m.UnreadDividerRow != tt.want {
				t.Fatalf("UnreadDividerRow = %d, want %d", m.UnreadDividerRow, tt.want)
			}
			if tt.want < 0 {
				return
			}
			if row := m.Rows[tt.want]; row.Kind != chatRowUnreadDivider || row.Key != chatUnreadDividerKey {
				t.Fatalf("row %d = %+v, want the unread divider", tt.want, row)
			}
			// The first unread message opens a new group under the divider.
			if below := m.Rows[tt.want+1]; below.Compact || below.GroupHead != tt.want+1 {
				t.Fatalf("message below divider compact=%v head=%d, want a group head", below.Compact, below.GroupHead)
			}
		})
	}
}

func TestUnreadDividerSplitsStatusRun(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raw := make([]*state.Message, 8)
	for i := range raw {
		raw[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$s%d", i)), RoomID: rid, Timestamp: t0.Add(time.Duration(i) * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, UnreadDivider: chatUnreadDivider{AfterID: "$s3"}})
	kinds := make([]chatRowKind, len(m.Rows))
	for i, r := range m.Rows {
		kinds[i] = r.Kind
	}
	want := []chatRowKind{chatRowStatusGroup, chatRowUnreadDivider, chatRowStatusGroup}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("row kinds = %v, want %v", kinds, want)
	}
	if got := m.IndexByEventID("$s4"); got != 2 {
		t.Fatalf("first unread status in row %d, want 2", got)
	}
}

func TestUnreadDividerStaysWhileReadingAndClearsOnReentry(t *testing.T) {
	rid := id.RoomID("!divider:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Divider", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = unreadTestMessages(rid, "m", t0, 0, 20)
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m9", Timestamp: t0.Add(9 * time.Minute)}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 300}})
	cv.SyncFromStore(nil)

	dividerAfter := func() id.EventID {
		cv.mu.Lock()
		defer cv.mu.Unlock()
		if i := cv.model.UnreadDividerRow; i > 0 {
			return cv.model.Rows[i-1].Msg.EventID
		}
		return ""
	}
	if got := dividerAfter(); got != "$m9" {
		t.Fatalf("divider after %q, want $m9", got)
	}
	if cv.IsFollowingBottom() {
		t.Fatal("restore with >= 8 unread must hold at unread divider, not follow bottom")
	}

	st.WithLock(func(s *state.Store) {
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m19", Timestamp: t0.Add(19 * time.Minute)}
		s.TimelineRev[rid]++
	})
	cv.SyncFromStore(nil)
	if got := dividerAfter(); got != "$m9" {
		t.Fatalf("divider moved to after %q while reading, want $m9", got)
	}

	cv.ResetForRoom(rid)
	cv.SyncFromStore(nil)
	if got := dividerAfter(); got != "" {
		t.Fatalf("divider after %q on re-entry with nothing unread", got)
	}
}

// newMarkerOutsideWindowApp builds a room whose read position is older than
// the 30 loaded live messages, with 300 unread on the server.
func newMarkerOutsideWindowApp(t *testing.T) (*App, *state.Store, id.RoomID, time.Time) {
	t.Helper()
	rid := id.RoomID("!backlog:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Backlog", UnreadMessages: 300, UnreadMainMessages: 300}
		s.Timelines[rid] = unreadTestMessages(rid, "l", t0.Add(10*time.Hour), 0, 30)
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$f9", Timestamp: t0.Add(9 * time.Minute)}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	return a, st, rid, t0
}

func waitRestored(t *testing.T, app *nsgotest.App, cv *chatView) {
	t.Helper()
	deadline := time.Now().Add(uiWaitLimit)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !cv.IsRestored() {
		t.Fatal("chat view never restored")
	}
	for range 4 {
		app.Advance(0)
	}
}

func TestUnreadMarkerOutsideWindowLoadsItsHistory(t *testing.T) {
	a, st, rid, t0 := newMarkerOutsideWindowApp(t)
	var requested id.EventID
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool) {
		requested = marker
		st.WithLock(func(s *state.Store) {
			s.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{
				TargetEventID: marker,
				Messages:      unreadTestMessages(roomID, "f", t0, 0, 40),
				HistoryStart:  state.HistoryReached,
				HistoryEnd:    state.HistoryMore,
			})
		})
		a.NotifyStateChanged()
		return marker, true
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if requested != "$f9" {
		t.Fatalf("loaded history around %q, want $f9", requested)
	}
	if !a.chatView.IsFocused() {
		t.Fatal("expected the history around the read marker on screen")
	}
	if len(app.Query("text:Unread messages")) != 1 {
		t.Fatal("unread divider not rendered")
	}
	if got := a.highlightedEvent.Get(); got != "" {
		t.Fatalf("restore highlighted %q like a jump", got)
	}

	// Reading down the loaded history moves the read position with it.
	_, contentH, vpH := a.chatView.Metrics()
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: contentH / 2},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	app.Advance(0)
	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
	if !pos.Timestamp.After(t0.Add(9*time.Minute)) || !pos.Timestamp.Before(t0.Add(40*time.Minute)) {
		t.Fatalf("read position %+v did not follow reading inside the loaded history", pos)
	}
}

func TestUnreadMarkerLoadFailureStaysNearUnread(t *testing.T) {
	a, _, _, _ := newMarkerOutsideWindowApp(t)
	a.chatView.focusReadMarkerFn = func(context.Context, id.RoomID, id.EventID) (id.EventID, bool) {
		return "", false
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if a.chatView.IsFocused() {
		t.Fatal("failed load left a focused timeline")
	}
	if _, evID, _, ok := a.chatView.TopPosition(); !ok || evID != "$l0" {
		t.Fatalf("top message %q, want the oldest loaded message $l0", evID)
	}
	if len(app.Query("text:Couldn't load the first unread message")) != 1 {
		t.Fatal("load failure was not reported")
	}
}

func newManyUnreadPillTestApp(t *testing.T, total, lastRead int) (*App, *state.Store, id.RoomID, time.Time) {
	t.Helper()
	rid := id.RoomID("!unread-pill:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{
			ID: rid, Name: "Unread Pill", HistoryStart: state.HistoryReached,
			UnreadNotifs: total - lastRead - 1,
		}
		msgs := make([]*state.Message, 0, total)
		for i := range total {
			sender := "@alice:example.org"
			name := "Alice"
			if i%2 == 1 {
				sender = "@bob:example.org"
				name = "Bob"
			}
			msgs = append(msgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     id.UserID(sender),
				SenderName: name,
				Timestamp:  t0.Add(time.Duration(i) * 2 * time.Minute),
				Body:       fmt.Sprintf("Message %d", i),
			})
		}
		s.Timelines[rid] = msgs
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   msgs[lastRead].EventID,
			Timestamp: msgs[lastRead].Timestamp,
		}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	return a, st, rid, t0
}

func checkUnreadDividerAtTop(t *testing.T, v *chatView) {
	t.Helper()
	top, _, _, ok := v.TopPosition()
	v.mu.Lock()
	divider := v.model.UnreadDividerRow
	v.mu.Unlock()
	if !ok || divider < 0 || top != divider {
		t.Fatalf("top row = %d (ok=%v), want unread divider at %d", top, ok, divider)
	}
}

func TestNewMessagesPillJumpsToFirstUnreadAndSwitchesToGoToBottom(t *testing.T) {
	a, st, rid, t0 := newManyUnreadPillTestApp(t, 60, 9)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	p := a.roles()
	pill := app.Find("id:chat-new-messages-pill")
	if got := pill.Style.Background; got != p.Accent {
		t.Fatalf("unread pill background = %v, want Accent %v", got, p.Accent)
	}
	app.Find("label:Jump to unread messages")
	app.Find("text:50 new messages")
	app.Find("id:chat-new-messages-avatars")

	// Clicking the unread pill jumps to the unread divider / first unread message,
	// marks visible messages read, and flips the pill to neutral "Go to bottom".
	app.Press("id:chat-new-messages-pill")
	for range 4 {
		app.Advance(0)
	}

	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected jumping to first unread of 50 not to land at bottom")
	}
	checkUnreadDividerAtTop(t, a.chatView)

	var lastRead id.EventID
	var remaining int
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
		remaining, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if lastRead == "$m9" || lastRead == "$m59" || remaining <= 0 || remaining >= 50 {
		t.Fatalf("after jumping to first unread: lastRead=%q remaining=%d, want partial read between $m10 and $m58", lastRead, remaining)
	}

	pill = app.Find("id:chat-new-messages-pill")
	if got := pill.Style.Background; got != p.Popover {
		t.Fatalf("pill background after jump = %v, want neutral Popover %v", got, p.Popover)
	}
	if len(app.Query("id:chat-new-messages-avatars")) != 0 {
		t.Fatal("expected avatars hidden once pill switches to Go to bottom")
	}
	app.Find("text:Go to bottom")

	// Another live message arriving while reading keeps the pill as "Go to bottom".
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m60",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  t0.Add(120 * time.Minute),
			Body:       "Arrived while reading",
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Find("text:Go to bottom")

	// Clicking "Go to bottom" jumps to the latest message and clears unread.
	app.Press("text:Go to bottom")
	for range 4 {
		app.Advance(0)
	}
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
		remaining, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if lastRead != "$m60" || remaining != 0 {
		t.Fatalf("after clicking Go to bottom: lastRead=%q remaining=%d, want $m60 and 0", lastRead, remaining)
	}
	if got := app.Query("id:chat-new-messages-pill"); len(got) != 0 {
		t.Fatalf("expected pill hidden at bottom, got %d", len(got))
	}

	// Scrolling back up and receiving a fresh message shows "1 new message" again.
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 100})
	app.Advance(0)
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m61",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  t0.Add(122 * time.Minute),
			Body:       "Fresh after catching up",
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Find("text:1 new message")
}

func TestNewMessagesPillFromStaleDividerJumpsToCurrentFirstUnread(t *testing.T) {
	a, st, rid, t0 := newManyUnreadPillTestApp(t, 60, 9)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	// User read down to $m25 (past the frozen divider at $m9), then scrolled up.
	st.WithLock(func(s *state.Store) {
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m25",
			Timestamp: t0.Add(25 * 2 * time.Minute),
		}
	})
	a.NotifyStateChanged()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)

	app.Find("text:34 new messages")
	app.Press("id:chat-new-messages-pill")
	for range 4 {
		app.Advance(0)
	}

	_, evID, _, ok := a.chatView.TopPosition()
	if !ok || evID != "$m26" {
		t.Fatalf("top message = %q (ok=%v), want current first unread $m26", evID, ok)
	}
	app.Find("text:Go to bottom")
}

func TestNewMessagesPillExitsUnrelatedFocusedTimelineToLiveFirstUnread(t *testing.T) {
	a, st, rid, t0 := newManyUnreadPillTestApp(t, 60, 9)
	st.WithLock(func(s *state.Store) {
		s.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{
			TargetEventID: "$old5",
			Messages:      unreadTestMessages(rid, "old", t0.Add(-24*time.Hour), 0, 20),
			HistoryStart:  state.HistoryReached,
			HistoryEnd:    state.HistoryMore,
		})
	})
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)
	if !a.chatView.IsFocused() {
		t.Fatal("expected initial focused timeline active")
	}

	app.Find("text:50 new messages")
	app.Press("id:chat-new-messages-pill")
	for range 4 {
		app.Advance(0)
	}

	if a.chatView.IsFocused() {
		t.Fatal("expected clicking unread pill to exit unrelated focused timeline")
	}
	checkUnreadDividerAtTop(t, a.chatView)
	app.Find("text:Go to bottom")
}

func TestNewMessagesPillInFocusedUnreadHistorySwitchesToJumpToLatest(t *testing.T) {
	a, st, rid, t0 := newMarkerOutsideWindowApp(t)
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool) {
		st.WithLock(func(s *state.Store) {
			s.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{
				TargetEventID: marker,
				Messages:      unreadTestMessages(roomID, "f", t0, 0, 40),
				HistoryStart:  state.HistoryReached,
				HistoryEnd:    state.HistoryMore,
			})
		})
		a.NotifyStateChanged()
		return marker, true
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	app.Find("text:300 new messages")
	app.Press("id:chat-new-messages-pill")
	for range 4 {
		app.Advance(0)
	}

	if !a.chatView.IsFocused() {
		t.Fatal("expected to stay in focused unread history after jumping to first unread")
	}
	checkUnreadDividerAtTop(t, a.chatView)

	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
	if !pos.Timestamp.After(t0.Add(9*time.Minute)) || !pos.Timestamp.Before(t0.Add(39*time.Minute)) {
		t.Fatalf("read position %+v did not mark visible focused unread messages read", pos)
	}

	pill := app.Find("id:chat-new-messages-pill")
	if got := pill.Style.Background; got != a.roles().Popover {
		t.Fatalf("pill background = %v, want Popover %v", got, a.roles().Popover)
	}
	app.Find("text:Jump to latest messages")

	app.Press("text:Jump to latest messages")
	for range 4 {
		app.Advance(0)
	}
	if a.chatView.IsFocused() {
		t.Fatal("expected Jump to latest messages to exit focused timeline")
	}
	st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
	if pos.EventID != "$l29" {
		t.Fatalf("read position after Jump to latest = %q, want $l29", pos.EventID)
	}
}

func TestNewMessagesPillLoadsOutOfWindowFirstUnreadViaContext(t *testing.T) {
	a, st, rid, t0 := newMarkerOutsideWindowApp(t)
	// Saved anchor keeps initial restore in the live window instead of auto-focusing $f9.
	st.WithLock(func(s *state.Store) {
		pos := s.ReadPositions[rid]
		pos.ScrollAnchorID = "$l5"
		s.ReadPositions[rid] = pos
	})
	var requested id.EventID
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool) {
		requested = marker
		st.WithLock(func(s *state.Store) {
			s.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{
				TargetEventID: marker,
				Messages:      unreadTestMessages(roomID, "f", t0, 0, 40),
				HistoryStart:  state.HistoryReached,
				HistoryEnd:    state.HistoryMore,
			})
		})
		a.NotifyStateChanged()
		return marker, true
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if a.chatView.IsFocused() {
		t.Fatal("expected initial restore to stay in live timeline at saved anchor")
	}

	app.Find("text:300 new messages")
	app.Press("id:chat-new-messages-pill")

	deadline := time.Now().Add(uiWaitLimit)
	for !a.chatView.IsFocused() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	for range 4 {
		app.Advance(0)
	}

	if requested != "$f9" {
		t.Fatalf("requested marker = %q, want $f9", requested)
	}
	if !a.chatView.IsFocused() {
		t.Fatal("expected focused timeline loaded for out-of-window first unread")
	}
	checkUnreadDividerAtTop(t, a.chatView)
	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
	if !pos.Timestamp.After(t0.Add(9 * time.Minute)) {
		t.Fatalf("read position %+v did not advance after loading out-of-window unread", pos)
	}
	app.Find("text:Jump to latest messages")
}
