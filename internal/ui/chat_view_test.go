// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestChatViewSyncSkipsUnchangedThreadsRev(t *testing.T) {
	for _, focused := range []bool{false, true} {
		t.Run(fmt.Sprintf("focused=%t", focused), func(t *testing.T) {
			rid := id.RoomID("!threads:example.org")
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Rooms[rid] = &state.Room{ID: rid}
				s.Timelines[rid] = []*state.Message{{EventID: "$root", RoomID: rid}}
				s.ThreadsRev[rid] = 7
				if focused {
					s.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{Messages: s.Timelines[rid]})
				}
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			a.SetInitialRoom(rid)
			cv := newChatView(a)
			cv.SyncFromStore(nil)
			initial := cv.model
			if initial == nil || initial.Source.ThreadsRev != 7 {
				t.Fatal("initial model lost the thread revision")
			}
			for range 3 {
				cv.SyncFromStore(nil)
				if cv.model != initial {
					t.Fatal("unchanged thread revision rebuilt the model")
				}
			}
			st.WithLock(func(s *state.Store) { s.ThreadsRev[rid]++ })
			cv.SyncFromStore(nil)
			if cv.model == initial || cv.model.Source.ThreadsRev != 8 {
				t.Fatal("thread revision change did not rebuild the model")
			}
		})
	}
}

func TestChatViewTimelineSnapshotSurvivesConcurrentBackfillAndResend(t *testing.T) {
	rid := id.RoomID("!chat:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid}
		s.Timelines[rid] = []*state.Message{{
			RoomID: rid, EventID: "~hicli-1", TransactionID: "hicli-1",
			Sender: "@alice:example.org", SenderName: "@alice:example.org", Body: "yes",
			ReplyTo:   &state.ReplyRef{EventID: "$question", Sender: "@bob:example.org", SenderName: "@bob:example.org"},
			IsPending: true, SendError: "offline",
		}}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.SyncFromStore(nil)
	initial := cv.model
	idx := initial.IndexByEventID("~hicli-1")
	if initial == nil || idx < 0 {
		t.Fatal("missing failed reply")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		st.WithLock(func(s *state.Store) {
			msg := s.Timelines[rid][0]
			msg.SenderName = "Alice"
			msg.SenderAvatarMXC = "mxc://example.org/alice"
			if msg.ReplyTo != nil {
				msg.ReplyTo.SenderName = "Bob"
			}
			msg.ReplyTo = state.ReplyRefFromMessage(&state.Message{
				EventID: "$question", Sender: "@bob:example.org", SenderName: "Bob", Body: "Ready?",
			})
			msg.SendError = ""
			s.TimelineRev[rid]++
		})
	}()
	// A recycled row can render from the previous model while sync updates the store.
	during := snapshotChatRow(initial.Rows[idx]).Msg
	<-done
	cv.SyncFromStore(nil)
	for _, msg := range []*state.Message{during, snapshotChatRow(initial.Rows[idx]).Msg} {
		if msg == nil || msg.ReplyTo == nil {
			t.Fatal("previous model lost the reply")
		}
		if msg.SenderName != "@alice:example.org" || msg.SenderAvatarMXC != "" ||
			msg.ReplyTo.EventID != "$question" || msg.ReplyTo.SenderName != "@bob:example.org" || msg.ReplyTo.Resolved ||
			!msg.IsPending || msg.SendError != "offline" {
			t.Fatalf("previous model changed: sender=%q avatar=%q reply=%+v pending=%t error=%q",
				msg.SenderName, msg.SenderAvatarMXC, msg.ReplyTo, msg.IsPending, msg.SendError)
		}
	}
	idx = cv.model.IndexByEventID("~hicli-1")
	if cv.model == nil || idx < 0 {
		t.Fatal("missing retried reply")
	}
	msg := snapshotChatRow(cv.model.Rows[idx]).Msg
	if msg == nil || msg.ReplyTo == nil || msg.SenderName != "Alice" || msg.SenderAvatarMXC != "mxc://example.org/alice" ||
		!msg.ReplyTo.Resolved || msg.ReplyTo.Snippet != "Ready?" || msg.ReplyTo.SenderName != "Bob" ||
		!msg.IsPending || msg.SendError != "" {
		t.Fatalf("new model missed backfill or retry: %+v", msg)
	}
}

func TestMessageSnapshotsEqualOptionalFields(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*state.Message)
	}{
		{"animation", func(m *state.Message) { *m.MediaAnimated = true }},
		{"animation unset", func(m *state.Message) { m.MediaAnimated = nil }},
		{"location", func(m *state.Message) { m.Location.Latitude = 42 }},
		{"location removed", func(m *state.Message) { m.Location = nil }},
		{"preview", func(m *state.Message) { m.LinkPreview.Title = "Updated" }},
		{"preview removed", func(m *state.Message) { m.LinkPreview = nil }},
		{"notice", func(m *state.Message) { m.ServerNotice.AdminContact = "mailto:alice@example.org" }},
		{"notice removed", func(m *state.Message) { m.ServerNotice = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &state.Message{
				MediaAnimated: new(bool),
				Location:      &state.Location{},
				LinkPreview:   &state.LinkPreview{},
				ServerNotice:  &state.ServerNotice{},
			}
			before := cloneMessageSnapshot(msg)
			if !messageSnapshotsEqual(before, msg) {
				t.Fatal("equal values at different addresses compared unequal")
			}
			tc.change(msg)
			if messageSnapshotsEqual(before, msg) || messageSnapshotsEqual(msg, before) {
				t.Fatal("snapshot missed an in-place change")
			}
		})
	}
}

func TestChatViewHeaderHairlineTracksScrollAndReset(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 60, 900, 600, nil)
	cv := a.chatView
	waitRestored(t, app, cv)
	check := func(want core.Color) {
		t.Helper()
		style := a.chatHeaderStyle()
		if style.Borders.Bottom != 1 || style.BorderColor != want {
			t.Fatalf("header bottom border = %vpt %v, want 1pt %v", style.Borders.Bottom, style.BorderColor, want)
		}
	}
	check(a.roles().Hairline)
	app.ScrollTo("id:chat-timeline-scroll", core.Point{})
	app.Settle()
	check(core.Transparent)

	ev := core.ScrollEvent{Size: core.Size{Height: 600}, ContentSize: core.Size{Height: 2400}, Programmatic: true}
	ev.Offset.Y = -1
	cv.OnScroll(nil, ev)
	check(core.Transparent)
	ev.Offset.Y = 1
	ev.ContentSize.Height = ev.Size.Height
	cv.OnScroll(nil, ev)
	check(core.Transparent)
	ev.ContentSize.Height = 2400
	cv.OnScroll(nil, ev)
	check(a.roles().Hairline)
	cv.OnScroll(nil, core.ScrollEvent{Stale: true})
	check(a.roles().Hairline)
	model := cv.model
	cv.ApplyModel(nil, &chatTimelineModel{Source: chatTimelineSource{RoomID: rid}})
	check(core.Transparent)
	cv.OnScroll(nil, ev)
	check(core.Transparent)
	cv.installModel(model, false)
	check(core.Transparent)
	cv.OnScroll(nil, ev)
	check(a.roles().Hairline)
	cv.ResetForRoom("!other:example.org")
	check(core.Transparent)
}

func TestChatViewFocusedReadOnlyAdvancesToReportedRows(t *testing.T) {
	a, st, rid, t0 := newMarkerOutsideWindowApp(t)
	st.WithLock(func(s *state.Store) {
		s.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{
			TargetEventID: "$f9",
			Messages:      unreadTestMessages(rid, "f", t0, 0, 40),
			HistoryStart:  state.HistoryReached,
			HistoryEnd:    state.HistoryMore,
		})
	})
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	cv := a.chatView
	waitRestored(t, app, cv)
	if _, ok := cv.ref.ListPosition(); !ok {
		t.Fatal("expected a mounted list with a committed position")
	}
	assertRead := func(want id.EventID) {
		t.Helper()
		st.WithRLock(func(s *state.Store) {
			if got := s.ReadPositions[rid].EventID; got != want {
				t.Fatalf("read position = %q, want %q", got, want)
			}
		})
	}
	// The scroll metrics put the average-height estimate well past $f12.
	ev := core.ScrollEvent{
		Offset:      core.Point{Y: 1500},
		ContentSize: core.Size{Width: 900, Height: 2400},
		Size:        core.Size{Width: 900, Height: 600},
	}
	cv.OnViewableItemsChange(core.ViewableItems{})
	cv.OnScroll(nil, ev)
	assertRead("$f9")
	last := cv.model.IndexByEventID("$f12")
	cv.OnViewableItemsChange(core.ViewableItems{Viewable: []core.ViewToken{
		{Index: last - 1, IsViewable: true},
		{Index: last, IsViewable: true},
	}})
	cv.OnScroll(nil, ev)
	assertRead("$f12")
}

func TestChatViewAsyncAnchorRestoreWithCollapsedStatusGroupStaysAligned(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 11, 50, 0, 0, time.UTC)
	rid := id.RoomID("!collapsed-anchor:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		// Initially only the latest message is loaded; saved anchor "$target" is older.
		s.Timelines[rid] = []*state.Message{
			{EventID: "$latest", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Timestamp: t0.Add(10 * time.Minute), Body: "latest"},
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$latest",
			Timestamp:          t0.Add(10 * time.Minute),
			ScrollAnchorID:     "$target",
			ScrollAnchorOffset: 6,
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool) {
		if target != "$target" {
			return "", false
		}
		st.WithLock(func(s *state.Store) {
			// Prepend 4 consecutive status events (collapses 4 -> 1, delta K=3)
			// followed by a multi-message group containing "$target".
			loaded := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$s4", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
				{EventID: "$target", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute), Body: "HTMX"},
				{EventID: "$g1", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute + time.Second), Body: "compact follow-up"},
				{EventID: "$g2", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil", SenderAbbr: "N", Timestamp: t0.Add(2 * time.Minute), Body: "next sender"},
			}
			// Add enough trailing messages so content exceeds the 600pt viewport and scrolling to row 1 does not clamp to 0.
			for i := 0; i < 20; i++ {
				loaded = append(loaded, &state.Message{
					EventID:    id.EventID(fmt.Sprintf("$tail%d", i)),
					RoomID:     roomID,
					Sender:     "@carol:example.org",
					SenderName: "Carol",
					SenderAbbr: "C",
					Timestamp:  t0.Add(time.Duration(3+i) * 3 * time.Minute),
					Body:       fmt.Sprintf("tail %d", i),
				})
			}
			s.Timelines[roomID] = append(loaded, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return target, true
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.rev = core.NewSignal(cx, uint64(0))
		a.selectedRoom = core.NewSignal(cx, rid)
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
		cx.Effect(func() {
			cv.SyncFromStore(cx)
		})
		return core.View{}
	}, nsgotest.Size(800, 600))

	// Advance until async loader finishes and posts back to UI thread.
	deadline := time.Now().Add(uiWaitLimit)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !cv.IsRestored() {
		t.Fatal("expected chatView to finish async anchor restore")
	}

	// Compiled model must have 25 rows: [status-group($s1..$s4), $target, $g1(compact), $g2, 20 tails, $latest].
	cv.mu.Lock()
	rowCount := cv.model.Len()
	cv.mu.Unlock()
	if rowCount != 25 {
		t.Fatalf("compiled model rows = %d, want 25 (4 status collapsed to 1 + 24 msgs)", rowCount)
	}

	// Leading rows and avatar spans compiled in model must match:
	// row 0 = status group (no avatar) + rows 1..2 = aleksana [2 rows] + row 3 = Nil [1 row].
	cv.mu.Lock()
	m := cv.model
	cv.mu.Unlock()
	if m.Len() < 4 || m.Rows[0].Key != "status-group:$s1" || len(m.AvatarSpans) < 2 ||
		m.AvatarSpans[0].Start != 1 || m.AvatarSpans[0].End != 2 || m.Rows[m.AvatarSpans[0].Start].Key != "$target" ||
		m.AvatarSpans[1].Start != 3 || m.AvatarSpans[1].End != 3 || m.Rows[m.AvatarSpans[1].Start].Key != "$g2" {
		t.Fatalf("model.AvatarSpans prefix = %+v (rows=%d)", m.AvatarSpans[:min(2, len(m.AvatarSpans))], m.Len())
	}
	if head := snapshotChatHead(m.Rows[m.AvatarSpans[0].Start]); head.Sender != "@aleksana:example.org" || head.Abbr != "a" {
		t.Fatalf("$target head snapshot = %+v, want aleksana", head)
	}
	if snap := snapshotChatRow(m.Rows[m.AvatarSpans[0].Start+1]); !snap.Compact || snap.Msg == nil || snap.Msg.Body != "compact follow-up" {
		t.Fatalf("$g1 snapshot = %+v, want compact follow-up", snap)
	}
}

func TestChatViewUnreadAutoFollowMapsLastReadThroughCollapsedStatusGroup(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!unread-collapsed:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Unread"}
		// 5 consecutive status events (collapses 5 -> 1 row at index 0), followed by $read (row 1),
		// then 10 unread messages ($u0..$u9 -> rows 2..11).
		msgs := []*state.Message{
			{EventID: "$s1", RoomID: rid, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
			{EventID: "$s2", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
			{EventID: "$s3", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
			{EventID: "$s4", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			{EventID: "$s5", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(4 * time.Second), IsStatus: true, StatusKind: state.StatusRoomNameChanged},
			{EventID: "$read", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(time.Minute), Body: "last read"},
		}
		for i := 0; i < 10; i++ {
			msgs = append(msgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$u%d", i)),
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  t0.Add(time.Duration(2+i) * time.Minute),
				Body:       fmt.Sprintf("unread %d", i),
			})
		}
		s.Timelines[rid] = msgs
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$read", Timestamp: t0.Add(time.Minute)}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 200}})
	cv.SyncFromStore(nil)

	// $read is at raw index 5, but compiled display index 1, so the unread
	// divider below it is display row 2, not raw index 6.
	cv.mu.Lock()
	dividerRow := cv.model.UnreadDividerRow
	cv.mu.Unlock()
	if dividerRow != 2 {
		t.Fatalf("after >=8 unread restore: UnreadDividerRow=%d, want 2", dividerRow)
	}
	if cv.IsFollowingBottom() {
		t.Fatal("expected IsFollowingBottom()=false after >=8 unread restore")
	}

	// Verify that real EventID is also used when TopPosition lands on the collapsed status group.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 800, Height: 2000},
		Size:        core.Size{Width: 800, Height: 200},
	})
	idx, evID, _, ok := cv.TopPosition()
	if !ok || idx != 0 || evID != "$s1" {
		t.Fatalf("TopPosition at top status group = (%d, %q, ok=%v), want (0, $s1, true) with real Matrix EventID", idx, evID, ok)
	}
}

func TestChatViewLegacySyntheticAnchorNormalizesAndReadWatermarkUsesRealEventID(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!legacy-anchor:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Legacy"}
		s.Timelines[rid] = []*state.Message{
			{EventID: "$m9", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(time.Hour), Body: "latest"},
		}
		// Legacy persisted anchor using synthetic "status-group:$s1" ID.
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:        "$s1",
			Timestamp:      t0,
			ScrollAnchorID: "status-group:$s1",
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	var requestedTarget id.EventID
	cv.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool) {
		requestedTarget = target
		st.WithLock(func(s *state.Store) {
			older := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$s4", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			}
			s.Timelines[roomID] = append(older, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return target, true
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.rev = core.NewSignal(cx, uint64(0))
		a.selectedRoom = core.NewSignal(cx, rid)
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
		cx.Effect(func() { cv.SyncFromStore(cx) })
		return core.View{}
	}, nsgotest.Size(800, 600))

	deadline := time.Now().Add(uiWaitLimit)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !cv.IsRestored() {
		t.Fatal("expected chatView to finish async anchor restore")
	}
	if requestedTarget != "$s1" {
		t.Fatalf("FocusReadMarker target = %q, want normalized real EventID $s1", requestedTarget)
	}

	// Scrolling over a collapsed status group must advance ReadPosition to the real last status event ($s4), never "status-group:$s1".
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = s.Timelines[rid][:4] // only the collapsed status group
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	_, contentH, vpH := cv.Metrics()
	statusIdx := cv.model.IndexByEventID("$s4")
	if statusIdx < 0 {
		t.Fatal("expected collapsed status group row for $s4")
	}
	cv.OnViewableItemsChange(core.ViewableItems{Viewable: []core.ViewToken{{Index: statusIdx, IsViewable: true}}})
	ev := core.ScrollEvent{
		Offset:       core.Point{Y: 0},
		ContentSize:  core.Size{Width: 800, Height: contentH},
		Size:         core.Size{Width: 800, Height: vpH},
		Programmatic: true,
	}
	cv.OnScroll(nil, ev)
	st.WithRLock(func(s *state.Store) {
		if got := s.ReadPositions[rid].EventID; got != "$s1" {
			t.Fatalf("programmatic restore advanced the read position to %q", got)
		}
	})
	ev.Programmatic = false
	cv.OnScroll(nil, ev)
	st.WithRLock(func(s *state.Store) {
		if got := s.ReadPositions[rid].EventID; got != "$s4" {
			t.Fatalf("ReadPosition.EventID after viewing status group = %q, want real event $s4", got)
		}
	})
}

func TestChatViewEndToEndAsyncAnchorWithCollapsedStatusGroupAvatarAlignment(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 11, 50, 0, 0, time.UTC)
	rid := id.RoomID("!e2e-collapsed-avatar:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
		// Initial 1-message stub while saved scroll anchor ($aleksana0) is older.
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$latest",
				RoomID:     rid,
				Sender:     "@carol:example.org",
				SenderName: "Carol",
				SenderAbbr: "C",
				Timestamp:  t0.Add(2 * time.Hour),
				Body:       "Latest message",
			},
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$latest",
			Timestamp:          t0.Add(2 * time.Hour),
			ScrollAnchorID:     "$aleksana0",
			ScrollAnchorOffset: 0,
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool) {
		if target != "$aleksana0" {
			return "", false
		}
		st.WithLock(func(s *state.Store) {
			// 4 consecutive status events collapse 4 -> 1 (K=3 index delta vs raw slice),
			// followed by aleksana (2 compact msgs), Nil Carulia (1 msg), and 20 trailing msgs.
			loaded := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberInvited, StatusTarget: "@nil:example.org", StatusTargetName: "Nil Carulia"},
				{EventID: "$s4", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil Carulia", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$aleksana0", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute), Body: "HTMX message one"},
				{EventID: "$aleksana1", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute + 5*time.Second), Body: "compact follow-up"},
				{EventID: "$nil0", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil Carulia", SenderAbbr: "NC", Timestamp: t0.Add(2 * time.Minute), Body: "Nil reply message"},
			}
			for i := 0; i < 20; i++ {
				loaded = append(loaded, &state.Message{
					EventID:    id.EventID(fmt.Sprintf("$c%d", i)),
					RoomID:     roomID,
					Sender:     "@carol:example.org",
					SenderName: "Carol",
					SenderAbbr: "C",
					Timestamp:  t0.Add(time.Duration(5+i*3) * time.Minute),
					Body:       fmt.Sprintf("Carol line %d", i),
				})
			}
			s.Timelines[roomID] = append(loaded, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return target, true
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	deadline := time.Now().Add(uiWaitLimit)
	for !a.chatView.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !a.chatView.IsRestored() {
		t.Fatal("expected chatView to finish async anchor restore")
	}
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// TopPosition must land on compiled row 1 ($aleksana0), not shifted by K=3.
	idx, evID, _, ok := a.chatView.TopPosition()
	if !ok || idx != 1 || evID != "$aleksana0" {
		t.Fatalf("TopPosition() = (%d, %q, ok=%v), want (1, $aleksana0, true)", idx, evID, ok)
	}

	// Verify sticky avatars sit beside their exact sender names (no K=3 shift, no duplicate avatar).
	for _, want := range []struct {
		key  string
		name string
	}{
		{"$aleksana0", "aleksana"},
		{"$nil0", "Nil Carulia"},
	} {
		nameFrame := app.Find("text:" + want.name).WindowFrame()
		avatarMatches := app.Query("id:sticky-avatar:" + want.key)
		if len(avatarMatches) != 1 {
			t.Fatalf("expected exactly 1 sticky-avatar:%s, got %d", want.key, len(avatarMatches))
		}
		avatarY := avatarMatches[0].WindowFrame().Origin.Y
		wantY := nameFrame.Origin.Y + messageAvatarMarginTop
		if math.Abs(float64(avatarY-wantY)) > 2 {
			t.Fatalf("%s avatar at y=%.1f, want beside sender name at %.1f", want.key, avatarY, wantY)
		}
	}

	// Collapsed status group must never spawn a sticky avatar, and no stray '?' fallback avatar may exist.
	if got := app.Query("id:sticky-avatar:status-group:$s1"); len(got) != 0 {
		t.Fatalf("status group unexpectedly mounted a sticky avatar: %d", len(got))
	}
	if stray := app.Query("text:?"); len(stray) != 0 {
		t.Fatalf("unexpected stray '?' fallback avatar rendered in timeline: %d", len(stray))
	}
}

func TestChatViewEndToEndInPlaceEditAndReactionUpdateRenderedRow(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!e2e-inplace:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EditRoom", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:       "$m0",
				RoomID:        rid,
				Sender:        "@alice:example.org",
				SenderName:    "Alice",
				SenderAbbr:    "A",
				Timestamp:     t0,
				Body:          "initial rich text",
				FormattedBody: "<p><strong>initial rich text</strong></p>",
			},
			{
				EventID:    "$m1",
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				SenderAbbr: "B",
				Timestamp:  t0.Add(time.Minute),
				Body:       "untouched sibling",
			},
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m1", Timestamp: t0.Add(time.Minute)}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 3; i++ {
		app.Advance(0)
	}
	if n := app.Find("text:untouched sibling"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected sibling message rendered, got %+v", n.Frame)
	}

	// Mutate $m0 in place (edit + reaction) and notify state changed.
	st.WithLock(func(s *state.Store) {
		m0 := s.Timelines[rid][0]
		m0.Body = "edited rich text"
		m0.FormattedBody = "<p><em>edited rich text</em></p>"
		m0.IsEdited = true
		m0.Reactions = []state.Reaction{{Key: "🔥", Count: 3}}
		s.TimelineRev[rid]++
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Advance(0)

	if n := app.Find("text:edited rich text"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected in-place edited rich text to render, got %+v", n.Frame)
	}
	if n := app.Find("text:🔥"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected in-place reaction to render, got %+v", n.Frame)
	}
	if n := app.Find("text:untouched sibling"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected untouched sibling to remain rendered, got %+v", n.Frame)
	}
}

func TestChatViewEndToEndStatusGroupAnchorPersistsRealEventIDAcrossRoomSwitch(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	roomA := id.RoomID("!e2e-sg-a:example.org")
	roomB := id.RoomID("!e2e-sg-b:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}

		tl := []*state.Message{
			{EventID: "$s1", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
			{EventID: "$s2", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
			{EventID: "$s3", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			{EventID: "$s4", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusRoomNameChanged},
			{EventID: "$s5", RoomID: roomA, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(4 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
		}
		for i := 0; i < 30; i++ {
			tl = append(tl, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$a%d", i)),
				RoomID:     roomA,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "A",
				Timestamp:  t0.Add(time.Duration(2+i*3) * time.Minute),
				Body:       fmt.Sprintf("Room A msg %d", i),
			})
		}
		s.Timelines[roomA] = tl
		s.ReadPositions[roomA] = state.ReadPosition{EventID: "$a29", Timestamp: tl[len(tl)-1].Timestamp}
		s.TimelineRev[roomA] = 1

		s.Timelines[roomB] = []*state.Message{
			{EventID: "$b0", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bob", SenderAbbr: "B", Timestamp: t0, Body: "Room B msg"},
		}
		s.ReadPositions[roomB] = state.ReadPosition{EventID: "$b0", Timestamp: t0}
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// Scroll to the very top so the collapsed status group is the top-visible row.
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	app.Advance(0)

	// Switch away to Room B: Room A must save real EventID "$s1", never "status-group:$s1".
	a.selectRoom(roomB)
	app.Advance(0)
	var savedAnchor id.EventID
	st.WithRLock(func(s *state.Store) {
		savedAnchor = s.ReadPositions[roomA].ScrollAnchorID
	})
	if savedAnchor != "$s1" {
		t.Fatalf("persisted ScrollAnchorID for status group = %q, want real EventID $s1", savedAnchor)
	}

	// Switch back to Room A: must restore to top with collapsed status group visible.
	a.selectRoom(roomA)
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}
	if n := app.Find("text:5 room updates"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected restored Room A to show '5 room updates' status group, got %+v", n.Frame)
	}
	idx, evID, _, ok := a.chatView.TopPosition()
	if !ok || idx != 0 || evID != "$s1" {
		t.Fatalf("restored TopPosition() = (%d, %q, ok=%v), want (0, $s1, true)", idx, evID, ok)
	}
}

// TestChatViewPinHoldsTargetWhenRowsGrowAfterMeasuring covers rows that grow
// after the viewport is measured, like a link preview that loads late: the
// pinned row stays where the restore put it until the user scrolls.
func TestChatViewDragEndIntoMomentumStaysHeld(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!fling:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Fling", HistoryStart: state.HistoryReached}
		for i := range 30 {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$fl%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
				Body:       fmt.Sprintf("fling msg %d", i),
			})
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Settle()

	beforeLen := a.chatView.model.Len()
	a.chatView.OnDragStart(rid)
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
			EventID:    "$fl_new",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  t0.Add(200 * time.Minute),
			Body:       "arrived during drag",
		})
		s.TimelineRev[rid]++
	})
	a.NotifyStateChanged()
	// Fling: OnDragEnd followed immediately by OnMomentumStart must never flicker
	// motionHeldSig to false or flush deferred splices mid-glide.
	a.chatView.OnDragEnd(rid, core.ScrollEvent{})
	a.chatView.OnMomentumStart()
	app.Advance(0)

	if !a.chatView.IsMotionHeld() {
		t.Fatal("motionHeldSig flickered off between OnDragEnd and OnMomentumStart")
	}
	if got := a.chatView.model.Len(); got != beforeLen {
		t.Fatalf("deferred splice flushed during drag->momentum handoff: len=%d, want %d", got, beforeLen)
	}

	a.chatView.OnMomentumEnd()
	app.Settle()
	if got := a.chatView.model.Len(); got != beforeLen+1 {
		t.Fatalf("deferred splice did not flush after OnMomentumEnd: len=%d, want %d", got, beforeLen+1)
	}
}

func TestChatViewOutOfWindowAnchorUsesContextFocusAndHidesScrollbar(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!anchorctx:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "AnchorCtx"}
		for i := range 25 {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$live%d", i)),
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  t0.Add(time.Hour + time.Duration(i)*time.Minute),
				Body:       fmt.Sprintf("live %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$old10",
			Timestamp:          t0.Add(10 * time.Minute),
			ScrollAnchorID:     "$old10",
			ScrollAnchorOffset: 14,
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	release := make(chan struct{})
	var requested id.EventID
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool) {
		requested = target
		<-release
		var msgs []*state.Message
		for i := range 30 {
			msgs = append(msgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$old%d", i)),
				RoomID:     roomID,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("old %d", i),
			})
		}
		st.WithLock(func(s *state.Store) {
			s.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{
				TargetEventID: target,
				Messages:      msgs,
				HistoryStart:  state.HistoryReached,
				HistoryEnd:    state.HistoryMore,
			})
		})
		a.NotifyStateChanged()
		return target, true
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// While waiting for /context, restoredSig must stay false.
	if a.chatView.IsRestoredSig() {
		t.Fatal("expected IsRestoredSig() == false while anchor /context is loading")
	}

	close(release)
	waitRestored(t, app, a.chatView)

	if requested != "$old10" {
		t.Fatalf("context focus requested %q, want $old10", requested)
	}
	if !a.chatView.IsRestoredSig() || !a.chatView.IsFocused() {
		t.Fatalf("expected restored focused timeline, restored=%v focused=%v", a.chatView.IsRestoredSig(), a.chatView.IsFocused())
	}
	if got := a.highlightedEvent.Get(); got != "" {
		t.Fatalf("saved anchor restore should not highlight %q like a jump", got)
	}
	if _, evID, off, ok := a.chatView.TopPosition(); !ok || evID != "$old10" || math.Abs(float64(off-14)) > 2 {
		t.Fatalf("restored top position = (%q, %.1f, ok=%v), want ($old10, 14, true)", evID, off, ok)
	}
}

func TestSnapshotRoomAnchorClearsWithinAwayFromBottomThreshold(t *testing.T) {
	roomA := id.RoomID("!deadzoneA:example.org")
	roomB := id.RoomID("!deadzoneB:example.org")
	st := state.NewStore()
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A"}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B"}
		for i := range 60 {
			s.Timelines[roomA] = append(s.Timelines[roomA], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$dz%d", i)),
				RoomID:     roomA,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("msg %d", i),
			})
		}
		s.ReadPositions[roomA] = state.ReadPosition{
			EventID:   "$dz59",
			Timestamp: t0.Add(59 * time.Minute),
		}
		s.Timelines[roomB] = []*state.Message{{
			EventID:    "$b0",
			RoomID:     roomB,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  t0,
			Body:       "hello B",
		}}
		s.ReadPositions[roomB] = state.ReadPosition{EventID: "$b0", Timestamp: t0}
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	// Scroll into the dead zone between chatAtBottomThreshold (8pt) and
	// chatAwayFromBottomThreshold (24pt): mode flips to free-scroll, yet the
	// "Go to bottom" pill stays hidden.
	_, contentH, vpH := a.chatView.Metrics()
	maxY := contentH - vpH
	if maxY <= chatAwayFromBottomThreshold*2 {
		t.Fatalf("expected scrollable timeline, got maxY=%v", maxY)
	}
	deadZoneY := maxY - (chatAtBottomThreshold+chatAwayFromBottomThreshold)/2
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: deadZoneY})
	app.Settle()

	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected dead-zone scroll to leave follow-bottom mode")
	}
	if a.chatView.IsAwayFromBottom() {
		t.Fatal("expected dead-zone scroll not to show Go to bottom pill")
	}

	// Leaving and re-entering roomA must clear the anchor (not persist the
	// dead-zone crop) and reopen at the bottom.
	a.selectRoom(roomB)
	app.Settle()
	var savedAnchor id.EventID
	st.WithRLock(func(s *state.Store) {
		savedAnchor = s.ReadPositions[roomA].ScrollAnchorID
	})
	if savedAnchor != "" {
		t.Fatalf("dead-zone leave persisted ScrollAnchorID = %q, want empty", savedAnchor)
	}

	a.selectRoom(roomA)
	waitRestored(t, app, a.chatView)
	if !a.chatView.IsFollowingBottom() {
		t.Fatal("expected roomA to reopen at bottom after leaving from within away-from-bottom threshold")
	}
}

func TestStatusRowUpdatesWhenRecycledAcrossRooms(t *testing.T) {
	st := state.NewStore()
	roomA := id.RoomID("!status-a:example.org")
	roomB := id.RoomID("!status-b:example.org")
	base := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}
		s.Timelines[roomA] = []*state.Message{
			{EventID: "$a1", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Body: "hello from A", Timestamp: base},
			{
				EventID: "$a2", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alicia",
				IsStatus: true, StatusKind: state.StatusDisplayNameChanged,
				StatusPrevValue: "AliceOldName", StatusValue: "AliciaNewName",
				Timestamp: base.Add(time.Minute),
			},
		}
		s.Timelines[roomB] = []*state.Message{
			{EventID: "$b1", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bob", Body: "hello from B", Timestamp: base},
			{
				EventID: "$b2", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bobby",
				IsStatus: true, StatusKind: state.StatusDisplayNameChanged,
				StatusPrevValue: "BobOldName", StatusValue: "BobbyNewName",
				Timestamp: base.Add(time.Minute),
			},
		}
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if len(app.Query("text:AliciaNewName")) == 0 {
		t.Fatal("expected Room A status row to display AliciaNewName")
	}

	// Switch to Room B: core.List recycles the chatRowPoolStatus cell from Room A.
	a.selectRoom(roomB)
	waitRestored(t, app, a.chatView)

	if len(app.Query("text:BobbyNewName")) == 0 {
		t.Fatal("expected Room B recycled status row to display BobbyNewName")
	}
	if len(app.Query("text:AliciaNewName")) != 0 {
		t.Fatal("recycled status row in Room B still shows stale Room A text AliciaNewName")
	}
}

func TestRecycledReplyRowKeepsAvatarBelowReplyPreview(t *testing.T) {
	st := state.NewStore()
	roomA := id.RoomID("!reply-a:example.org")
	roomB := id.RoomID("!reply-b:example.org")
	base := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}
		s.Timelines[roomA] = []*state.Message{
			{
				EventID: "$ra1", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A",
				MsgType: "m.text", Body: "hello", Timestamp: base,
				ReplyTo: &state.ReplyRef{EventID: "$origA", Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Snippet: "prev"},
			},
		}
		s.Timelines[roomB] = []*state.Message{
			{
				EventID: "$rb1", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bob", SenderAbbr: "B",
				MsgType: "m.text", Body: "world", Timestamp: base,
				ReplyTo: &state.ReplyRef{EventID: "$origB", Sender: "@bob:example.org", SenderName: "Bob", SenderAbbr: "B", Snippet: "prev"},
			},
		}
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	_, defaultPadTop := a.messageRowHeadSpacing()
	keyA := chatMessageKey(st.Timelines[roomA][0])
	bodyYA := a.chatView.headBodyY(keyA, defaultPadTop)
	if bodyYA <= defaultPadTop+4 {
		t.Fatalf("Room A reply bodyY = %v, expected > %v", bodyYA, defaultPadTop+4)
	}

	// Switch to Room B: headBodyYMap was cleared and the recycled head cell has the
	// same body bounds as Room A, so OnLayout does not fire again.
	a.selectRoom(roomB)
	waitRestored(t, app, a.chatView)

	keyB := chatMessageKey(st.Timelines[roomB][0])
	bodyYB := a.chatView.headBodyY(keyB, defaultPadTop)
	if bodyYB <= defaultPadTop+4 {
		t.Fatalf("Room B recycled reply bodyY = %v (fallback %v), expected > %v", bodyYB, defaultPadTop, defaultPadTop+4)
	}
}

func TestRecycledStickyAvatarUpdatesProfileBadge(t *testing.T) {
	st := state.NewStore()
	roomA := id.RoomID("!pmp-a:example.org")
	roomB := id.RoomID("!pmp-b:example.org")
	base := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}
		s.Timelines[roomA] = []*state.Message{
			{
				EventID: "$pa1", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A",
				MsgType: "m.text", Body: "with per-message profile", Timestamp: base,
				PerMessageProfile: &state.PerMessageProfile{DisplayName: "AlterAlice"},
			},
		}
		s.Timelines[roomB] = []*state.Message{
			{
				EventID: "$pb1", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bob", SenderAbbr: "B",
				MsgType: "m.text", Body: "normal message", Timestamp: base,
			},
		}
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if !app.Exists("id:pmp-original-avatar") {
		t.Fatal("expected Room A per-message-profile avatar to show pmp-original-avatar")
	}

	// Switch to Room B: StickyAccessory cell recycles from PMP message to normal message.
	a.selectRoom(roomB)
	waitRestored(t, app, a.chatView)

	if app.Exists("id:pmp-original-avatar") {
		t.Fatal("recycled StickyAccessory cell in Room B still shows stale pmp-original-avatar badge")
	}
}
