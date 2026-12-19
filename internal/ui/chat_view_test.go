// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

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
	cv.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
		if target != "$target" {
			return false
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
		return true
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
	deadline := time.Now().Add(2 * time.Second)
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

	// TopPosition must land on row 1 ($target), NOT row 4 (raw index offset by K=3).
	idx, evID, _, ok := cv.TopPosition()
	if !ok || idx != 1 || evID != "$target" {
		t.Fatalf("TopPosition() = (%d, %q, ok=%v), want (1, $target, true)", idx, evID, ok)
	}

	// Leading groups published to UI must match compiled model exactly:
	// 1 status group (HasAvatar=false) + aleksana [2 rows] + Nil [1 row].
	groups := cv.groupsSig.GetUntracked()
	wantPrefix := []chatGroupItem{
		{Key: "status-group:$s1", HasAvatar: false},
		{Key: "$target", HasAvatar: true},
		{Key: "$g2", HasAvatar: true},
	}
	if len(groups) < len(wantPrefix) || !slices.Equal(groups[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("groupsSig prefix = %+v, want %+v", groups, wantPrefix)
	}
	if keys := cv.groupSlots["$target"].rowKeysSig.GetUntracked(); !slices.Equal(keys, []string{"$target", "$g1"}) {
		t.Fatalf("$target group rows = %v, want [$target $g1]", keys)
	}
	if head := cv.groupSlots["$target"].headSig.GetUntracked(); head.Sender != "@aleksana:example.org" || head.Abbr != "a" {
		t.Fatalf("$target head snapshot = %+v, want aleksana", head)
	}
	if snap := cv.rowSlots["$g1"].sig.GetUntracked(); !snap.Compact || snap.Msg == nil || snap.Msg.Body != "compact follow-up" {
		t.Fatalf("$g1 snapshot = %+v, want compact follow-up", snap)
	}
}

func TestChatViewFineGrainedRowSignalsIsolateSingleRowUpdate(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!finegrain:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Fine"}
		for i := 0; i < 6; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     id.UserID(fmt.Sprintf("@u%d:example.org", i)),
				SenderName: fmt.Sprintf("User%d", i),
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("body %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m5", Timestamp: t0.Add(5 * time.Minute)}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	runs := make(map[string]int)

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
		return core.View{
			Children: []core.Node{
				core.Each(
					func() []chatGroupItem { return cv.groupsSig.Get() },
					func(g chatGroupItem) string { return g.Key },
					func(groupCx *core.Scope, item func() chatGroupItem, _ func() int) core.Node {
						slot := cv.BindGroupSlot(groupCx, item().Key)
						return core.View{
							Children: []core.Node{
								core.Each(
									func() []string { return slot.rowKeysSig.Get() },
									func(k string) string { return k },
									func(rowCx *core.Scope, keyFn func() string, _ func() int) core.Node {
										rkey := keyFn()
										rslot := cv.BindRowSlot(rowCx, rkey)
										return core.Text{
											ContentFunc: func() string {
												runs[rkey]++
												snap := rslot.sig.Get()
												if snap.Msg != nil {
													return snap.Msg.Body
												}
												return ""
											},
										}
									},
								),
							},
						}
					},
				),
			},
		}
	}, nsgotest.Size(800, 600))
	app.Advance(0)

	before := make(map[string]int, len(runs))
	for k, c := range runs {
		before[k] = c
	}

	// Mutate ONLY $m2 in place (just like matrix/state reaction & edit updates do) and bump TimelineRev.
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid][2].Body = "edited body 2"
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	if runs["$m2"] <= before["$m2"] {
		t.Fatalf("expected $m2 binding to re-run on edit, before=%d after=%d", before["$m2"], runs["$m2"])
	}
	for i := 0; i < 6; i++ {
		k := fmt.Sprintf("$m%d", i)
		if k == "$m2" {
			continue
		}
		if runs[k] != before[k] {
			t.Fatalf("untouched sibling row %s re-ran on $m2 edit: before=%d after=%d", k, before[k], runs[k])
		}
	}

	// Unrelated App.rev update (e.g. typing indicator in another room) must trigger 0 row updates.
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	for i := 0; i < 6; i++ {
		k := fmt.Sprintf("$m%d", i)
		want := before[k]
		if k == "$m2" {
			want = runs["$m2"]
		}
		if runs[k] != want {
			t.Fatalf("unrelated rev bump re-ran row %s: got %d want %d", k, runs[k], want)
		}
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
	gotMode := cv.mode
	gotKey := cv.pin.key
	gotHint := cv.pin.rowHint
	cv.mu.Unlock()
	if gotMode != chatModePinned || gotKey != chatUnreadDividerKey || gotHint != 2 {
		t.Fatalf("after >=8 unread restore: mode=%d key=%q hint=%d, want (Pinned, %s, 2)", gotMode, gotKey, gotHint, chatUnreadDividerKey)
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

func TestChatViewAnimatedJumpStateMachineAndPageScroll(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!sm:example.org")
	raw := make([]*state.Message, 80)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    "@alice:example.org",
			Timestamp: t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:      fmt.Sprintf("message %d", i),
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	cv := newChatView(nil)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	cv.installModel(m, false)
	cv.mu.Lock()
	cv.restored = true
	cv.mu.Unlock()

	_, contentH, vpH := cv.Metrics()
	maxY := contentH - vpH
	// Start ~1.2 viewports above bottom so ScrollToEnd(animated=true) stays animated.
	startY := maxY - vpH*1.2
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeFreeScroll {
		t.Fatalf("mode = %d, want FreeScroll", cv.Mode())
	}

	cv.ScrollToEnd(true, true)
	if cv.Mode() != chatModeAnimatingJump || !cv.IsFollowingBottom() {
		t.Fatalf("after animated ScrollToEnd: mode=%d follow=%v, want AnimatingJump & true", cv.Mode(), cv.IsFollowingBottom())
	}

	// Mid-animation progress frame stays AnimatingJump.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY + vpH*0.5},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeAnimatingJump {
		t.Fatalf("mid-animation mode = %d, want AnimatingJump", cv.Mode())
	}

	// Reverse wheel scroll interrupts immediately.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY + vpH*0.2},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeFreeScroll || cv.IsFollowingBottom() {
		t.Fatalf("after reverse interrupt: mode=%d follow=%v, want FreeScroll & false", cv.Mode(), cv.IsFollowingBottom())
	}

	// Far jump (> 2 viewports) downgrades to instant Pinned.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToEnd(true, true)
	if cv.Mode() == chatModeAnimatingJump {
		t.Fatal("expected >2-viewport ScrollToEnd to downgrade from AnimatingJump to instant")
	}

	// PageUp repeated mid-flight steps from previous target.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 2000},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	page := vpH * chatPageFraction
	cv.PageScroll(nil, -1)
	cv.mu.Lock()
	t1 := cv.page.toY
	cv.mu.Unlock()
	if math.Abs(float64(t1-(2000-page))) > 0.5 {
		t.Fatalf("first PageScroll target = %.1f, want %.1f", t1, 2000-page)
	}
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1850},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.PageScroll(nil, -1)
	cv.mu.Lock()
	t2 := cv.page.toY
	cv.mu.Unlock()
	if math.Abs(float64(t2-(2000-2*page))) > 0.5 {
		t.Fatalf("repeated PageScroll target = %.1f, want %.1f", t2, 2000-2*page)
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
	cv.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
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
		return true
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

	deadline := time.Now().Add(2 * time.Second)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if requestedTarget != "$s1" {
		t.Fatalf("loadMessageContext target = %q, want normalized real EventID $s1", requestedTarget)
	}

	// Scrolling over a collapsed status group must advance ReadPosition to the real last status event ($s4), never "status-group:$s1".
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = s.Timelines[rid][:4] // only the collapsed status group
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	_, contentH, vpH := cv.Metrics()
	// First event delivers the platform echo of the restore ScrollTo(0); second is user scroll.
	ev := core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 800, Height: contentH},
		Size:        core.Size{Width: 800, Height: vpH},
	}
	cv.OnScroll(nil, ev)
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
	a.chatView.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
		if target != "$aleksana0" {
			return false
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
		return true
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	deadline := time.Now().Add(2 * time.Second)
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
	scroll := app.Find("id:chat-timeline-scroll")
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
		avatarY := avatarMatches[0].WindowFrame().Origin.Y + scroll.StickyShift(avatarMatches[0].ID)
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
func TestChatViewPinHoldsTargetWhenRowsGrowAfterMeasuring(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!pin-hold:example.org")
	raw := make([]*state.Message, 80)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    "@alice:example.org",
			Timestamp: t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:      fmt.Sprintf("message %d", i),
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	cv := newChatView(nil)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	cv.installModel(m, false)
	cv.mu.Lock()
	cv.restored = true
	cv.mu.Unlock()

	const target = 40
	cv.ScrollToIndexAt(target, 0.25, 0, false, false)
	screenY := func() core.Points {
		cv.mu.Lock()
		defer cv.mu.Unlock()
		return cv.layout.OffsetAt(target) - cv.scrollY
	}
	measureViewport := func() {
		cv.mu.Lock()
		first := cv.layout.IndexAtY(cv.scrollY)
		last := cv.layout.IndexAtY(cv.scrollY + cv.layout.viewportH)
		heights := make(map[string]core.Points)
		for i := first; i <= last; i++ {
			heights[m.Rows[i].Key] = cv.layout.RowHeight(i)
		}
		cv.mu.Unlock()
		for k, h := range heights {
			cv.OnRowMeasured(k, 0, h)
		}
	}
	measureViewport()
	want := screenY()

	// A row between the top of the viewport and the target grows.
	grown := m.Rows[target-1].Key
	cv.mu.Lock()
	h := cv.layout.RowHeight(target - 1)
	cv.mu.Unlock()
	cv.OnRowMeasured(grown, 0, h+linkPreviewRowHeight)
	if got := screenY(); math.Abs(float64(got-want)) > 0.5 {
		t.Fatalf("target moved from %v to %v after a row above it grew", want, got)
	}
	if cv.Mode() != chatModePinned {
		t.Fatalf("mode = %d, want Pinned until the user scrolls", cv.Mode())
	}

	// Older history and a new message arrive while the pin holds.
	older := make([]*state.Message, 10)
	for i := range older {
		older[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$old%d", i)),
			RoomID:    rid,
			Sender:    "@bob:example.org",
			Timestamp: t0.Add(-time.Duration(10-i) * 5 * time.Minute),
			Body:      fmt.Sprintf("older %d", i),
		}
	}
	newer := &state.Message{EventID: "$new", RoomID: rid, Sender: "@bob:example.org", Timestamp: t0.Add(time.Duration(len(raw)) * 5 * time.Minute), Body: "new"}
	m = buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: append(append(older, raw...), newer)})
	cv.installModel(m, false)
	targetKey := string(raw[target].EventID)
	cv.mu.Lock()
	got := cv.layout.OffsetAt(m.IndexByKey(targetKey)) - cv.scrollY
	cv.mu.Unlock()
	if math.Abs(float64(got-want)) > 0.5 || cv.Mode() != chatModePinned {
		t.Fatalf("after splices: target at %v mode=%d, want %v Pinned", got, cv.Mode(), want)
	}

	_, contentH, vpH := cv.Metrics()
	cv.mu.Lock()
	y := cv.scrollY
	cv.mu.Unlock()
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: y - 120},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeFreeScroll {
		t.Fatalf("mode after user scroll = %d, want FreeScroll", cv.Mode())
	}
}

func TestChatViewRoomSwitchPublishesRestoredWindowOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	roomA := id.RoomID("!switch-a:example.org")
	roomB := id.RoomID("!switch-b:example.org")
	roomC := id.RoomID("!switch-c-empty:example.org")

	makeMsgs := func(rid id.RoomID, prefix string, n int) []*state.Message {
		msgs := make([]*state.Message, n)
		for i := range msgs {
			msgs[i] = &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$%s%d", prefix, i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
				Body:       fmt.Sprintf("%s message %d", prefix, i),
			}
		}
		return msgs
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A"}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B"}
		s.Rooms[roomC] = &state.Room{ID: roomC, Name: "Room C"}
		s.Timelines[roomA] = makeMsgs(roomA, "a", 80)
		s.Timelines[roomB] = makeMsgs(roomB, "b", 80)
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	var published [][]chatGroupItem
	var stop func()
	app.Post(func() {
		cx := a.chatView.bindCx
		stop = cx.Effect(func() {
			items := a.chatView.groupsSig.Get()
			published = append(published, slices.Clone(items))
		})
	})
	app.Advance(0)
	published = published[:0]

	app.Post(func() {
		a.selectRoom(roomB)
	})
	app.Advance(0)
	if stop != nil {
		app.Post(stop)
	}

	if len(published) == 0 {
		t.Fatal("expected groupsSig to update on room switch")
	}
	for i, batch := range published {
		if len(batch) == 0 {
			t.Fatalf("publish #%d emitted an empty window during room switch", i)
		}
		for _, g := range batch {
			if g.Key == "$b0" {
				t.Fatalf("publish #%d mounted scrollY=0 top row $b0 before restoring bottom", i)
			}
		}
	}
	last := published[len(published)-1]
	hasTail := false
	for _, g := range last {
		if g.Key == "$b79" {
			hasTail = true
			break
		}
	}
	if !hasTail {
		t.Fatalf("final published groups %v do not include bottom row $b79", last)
	}
	if !a.chatView.IsRestored() {
		t.Fatal("expected Room B to be restored after room switch")
	}

	// Switching to an empty room must still clear the mounted window and show empty state.
	app.Post(func() {
		a.selectRoom(roomC)
	})
	app.Advance(0)
	if !a.chatView.IsEmpty() {
		t.Fatal("expected empty state after switching to empty room")
	}
	if got := a.chatView.groupsSig.GetUntracked(); len(got) != 0 {
		t.Fatalf("expected no mounted groups in empty room, got %v", got)
	}
}

func TestChatViewColdStartRestoresSynchronouslyInFirstCommit(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		anchorID     id.EventID
		wantPresent  string
		wantNotMount string
	}{
		{
			name:         "bottom",
			wantPresent:  "text:cold message 79",
			wantNotMount: "$c0",
		},
		{
			name:         "saved_anchor",
			anchorID:     "$c50",
			wantPresent:  "text:cold message 50",
			wantNotMount: "$c0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rid := id.RoomID("!cold-" + tc.name + ":example.org")
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@me:example.org"
				s.Rooms[rid] = &state.Room{ID: rid, Name: "Cold"}
				msgs := make([]*state.Message, 80)
				for i := range msgs {
					msgs[i] = &state.Message{
						EventID:    id.EventID(fmt.Sprintf("$c%d", i)),
						RoomID:     rid,
						Sender:     "@alice:example.org",
						SenderName: "Alice",
						Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
						Body:       fmt.Sprintf("cold message %d", i),
					}
				}
				s.Timelines[rid] = msgs
				s.TimelineRev[rid] = 1
				if tc.anchorID != "" {
					s.ReadPositions[rid] = state.ReadPosition{
						EventID:        "$c79",
						ScrollAnchorID: tc.anchorID,
					}
				}
			})

			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			a.SetInitialRoom(rid)
			// Do not call app.Advance: cold-start restore must finish inside the first Commit.
			app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))

			if !a.chatView.IsRestored() {
				t.Fatal("expected cold start to restore synchronously inside first commit")
			}
			if scroll := app.Find("id:chat-timeline-scroll"); scroll.Offset.Y <= 0 {
				t.Fatalf("first-commit scroll offset = %v, want > 0", scroll.Offset.Y)
			}
			if target := app.Find(tc.wantPresent); target.Frame.Size.Width <= 0 {
				t.Fatalf("expected %s to be laid out in first commit, got frame=%+v", tc.wantPresent, target.Frame)
			}
			for _, g := range a.chatView.groupsSig.GetUntracked() {
				if g.Key == tc.wantNotMount {
					t.Fatalf("cold start mounted top-of-history row %s", tc.wantNotMount)
				}
			}
		})
	}
}

func TestChatViewFirstCommitLandsOnMeasuredTargetWithoutSecondFrameJump(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	makeRichMsgs := func(rid id.RoomID, prefix string, n int) []*state.Message {
		msgs := make([]*state.Message, n)
		for i := range msgs {
			// Mix short single-line and multi-paragraph / formatted bodies so real
			// laid-out row heights diverge noticeably from estimateChatRowHeight.
			body := fmt.Sprintf("%s short %d", prefix, i)
			if i%2 == 0 {
				body = fmt.Sprintf("%s **heading %d**\n\n- item alpha with extra wrapping words to diverge from estimate\n- item beta with another line of text\n\nfinal line %d", prefix, i, i)
			}
			msgs[i] = &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$%s%d", prefix, i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
				Body:       body,
			}
		}
		return msgs
	}

	roomStart := id.RoomID("!stage2-start:example.org")
	roomBottom := id.RoomID("!stage2-bottom:example.org")
	roomAnchor := id.RoomID("!stage2-anchor:example.org")
	roomUnread := id.RoomID("!stage2-unread:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		for _, r := range []struct {
			id   id.RoomID
			name string
			pref string
		}{
			{roomStart, "Start", "s"},
			{roomBottom, "Bottom", "b"},
			{roomAnchor, "Anchor", "a"},
			{roomUnread, "Unread", "u"},
		} {
			s.Rooms[r.id] = &state.Room{ID: r.id, Name: r.name, HistoryStart: state.HistoryReached}
			s.Timelines[r.id] = makeRichMsgs(r.id, r.pref, 60)
			s.TimelineRev[r.id] = 1
		}
		s.ReadPositions[roomAnchor] = state.ReadPosition{
			EventID:            "$a59",
			ScrollAnchorID:     "$a35",
			ScrollAnchorOffset: 12,
		}
		s.ReadPositions[roomUnread] = state.ReadPosition{
			EventID:   "$u40",
			Timestamp: t0.Add(40 * 5 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomStart)
	// Cold start: verify first commit already lands at measured bottom before any Advance.
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	{
		scroll := app.Find("id:chat-timeline-scroll")
		a.chatView.mu.Lock()
		wantY := a.chatView.layout.MaxScrollY()
		measured := a.chatView.layout.ViewportMeasured(scroll.Offset.Y)
		a.chatView.mu.Unlock()
		if !measured {
			t.Fatal("cold start: expected viewport rows to be measured in first commit")
		}
		if math.Abs(float64(scroll.Offset.Y-wantY)) > 1 {
			t.Fatalf("cold start first-commit offset = %.2f, want measured bottom %.2f", scroll.Offset.Y, wantY)
		}
		firstOffset := scroll.Offset.Y
		app.Advance(0)
		if after := app.Find("id:chat-timeline-scroll").Offset.Y; math.Abs(float64(after-firstOffset)) > 1 {
			t.Fatalf("cold start jumped on second frame: %.2f -> %.2f", firstOffset, after)
		}
		a.chatView.mu.Lock()
		moved := a.chatView.userMoved
		following := a.chatView.isFollowBottomLocked()
		a.chatView.mu.Unlock()
		if !following || moved {
			t.Fatalf("cold start echo corrupted state: following=%v userMoved=%v", following, moved)
		}
	}

	cases := []struct {
		name           string
		room           id.RoomID
		wantFollow     bool
		wantMode       chatScrollMode
		wantUserMoved  bool
		expectedTarget func(*chatView) core.Points
	}{
		{
			name:          "enter_bottom",
			room:          roomBottom,
			wantFollow:    true,
			wantMode:      chatModeFollowBottom,
			wantUserMoved: false,
			expectedTarget: func(v *chatView) core.Points {
				return v.layout.MaxScrollY()
			},
		},
		{
			name:          "saved_anchor",
			room:          roomAnchor,
			wantFollow:    false,
			wantMode:      chatModePinned,
			wantUserMoved: true,
			expectedTarget: func(v *chatView) core.Points {
				idx := v.model.IndexByEventID("$a35")
				return v.layout.ClampY(v.layout.OffsetAt(idx) + 12)
			},
		},
		{
			name:          "unread_divider",
			room:          roomUnread,
			wantFollow:    false,
			wantMode:      chatModePinned,
			wantUserMoved: true,
			expectedTarget: func(v *chatView) core.Points {
				idx := v.model.UnreadDividerRow
				free := v.layout.viewportH - v.layout.RowHeight(idx)
				return v.layout.ClampY(v.layout.OffsetAt(idx) - free)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prevScrolls := len(app.Find("id:chat-timeline-scroll").Scrolls)
			// Run selectRoom synchronously via Post + single Advance to flush only its commit.
			a.selectRoom(tc.room)
			app.Advance(0)

			scroll := app.Find("id:chat-timeline-scroll")
			a.chatView.mu.Lock()
			wantY := tc.expectedTarget(a.chatView)
			measured := a.chatView.layout.ViewportMeasured(scroll.Offset.Y)
			gotMode := a.chatView.mode
			gotFollow := a.chatView.isFollowBottomLocked()
			gotMoved := a.chatView.userMoved
			a.chatView.mu.Unlock()

			if !measured {
				t.Fatalf("%s: viewport rows not measured after room switch commit", tc.name)
			}
			if math.Abs(float64(scroll.Offset.Y-wantY)) > 1 {
				t.Fatalf("%s: platform offset = %.2f, want measured target %.2f", tc.name, scroll.Offset.Y, wantY)
			}
			issued := scroll.Scrolls[prevScrolls:]
			// Expect at most initial estimated ScrollTo + coalesced per-round measured corrections (never per-row).
			if len(issued) == 0 || len(issued) > 3 {
				t.Fatalf("%s: expected 1..3 coalesced ScrollTo commands, got %d: %+v", tc.name, len(issued), issued)
			}
			if gotMode != tc.wantMode || gotFollow != tc.wantFollow || gotMoved != tc.wantUserMoved {
				t.Fatalf("%s: post-echo state mode=%d follow=%v userMoved=%v, want mode=%d follow=%v userMoved=%v",
					tc.name, gotMode, gotFollow, gotMoved, tc.wantMode, tc.wantFollow, tc.wantUserMoved)
			}

			// A subsequent frame must not jump or emit additional ScrollTo commands.
			offsetAfterFirst := scroll.Offset.Y
			scrollCountAfterFirst := len(scroll.Scrolls)
			app.Advance(0)
			scroll2 := app.Find("id:chat-timeline-scroll")
			if math.Abs(float64(scroll2.Offset.Y-offsetAfterFirst)) > 1 {
				t.Fatalf("%s: jumped on second frame: %.2f -> %.2f", tc.name, offsetAfterFirst, scroll2.Offset.Y)
			}
			if len(scroll2.Scrolls) != scrollCountAfterFirst {
				t.Fatalf("%s: second frame issued extra scroll commands: %+v", tc.name, scroll2.Scrolls[scrollCountAfterFirst:])
			}
		})
	}
}

func TestChatViewBatchedRowLayoutDoesNotOverwriteExpectedYBeforeFlush(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!expected-y:example.org")
	raw := make([]*state.Message, 30)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$e%d", i)),
			RoomID:    rid,
			Sender:    "@alice:example.org",
			Timestamp: t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:      fmt.Sprintf("msg %d", i),
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	cv := newChatView(nil)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	cv.installModelWith(m, chatInstallOpts{initialPin: &chatPinTarget{end: true, followOnSettle: true}})

	cv.mu.Lock()
	estY := cv.expectedY
	hasExp := cv.hasExpectedY
	cv.mu.Unlock()
	if !hasExp || estY <= 0 {
		t.Fatalf("initial expectedY = (%v, %v), want (>0, true)", estY, hasExp)
	}

	// Recording a batched row height change must not overwrite expectedY before flush issues ScrollTo.
	cv.onRowLayout(m.Rows[len(m.Rows)-1].Key, 0, 140)
	cv.mu.Lock()
	midExp := cv.expectedY
	cv.mu.Unlock()
	if midExp != estY {
		t.Fatalf("onRowLayout overwrote expectedY from %.2f to %.2f before ScrollTo was issued", estY, midExp)
	}

	// A simultaneous viewport resize absorbs the pending row correction.
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 350}})
	if cv.rowFlushPending {
		t.Fatal("viewport did not flush pending rows")
	}
	cv.mu.Lock()
	afterExp := cv.expectedY
	wantY := cv.layout.MaxScrollY()
	cv.mu.Unlock()
	if math.Abs(float64(afterExp-wantY)) > 0.5 {
		t.Fatalf("after resize expectedY = %.2f, want %.2f", afterExp, wantY)
	}
}

func TestChatViewPublishWindowFastPathUpdatesOffsetsWithoutRebuildingGroups(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!fastpub:example.org")
	raw := make([]*state.Message, 120)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$fp%d", i)),
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:       fmt.Sprintf("fast path msg %d", i),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "FastPub", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = raw
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Clear memoized rowSnaps without changing pubValid/pubModel/pubFirst/pubLast:
	// if publishWindow takes the fast path, it must update totalHSig without touching rowSnaps.
	a.chatView.mu.Lock()
	if !a.chatView.pubValid {
		a.chatView.mu.Unlock()
		t.Fatal("expected pubValid=true after initial publish")
	}
	pubFirst, pubLast := a.chatView.pubFirst, a.chatView.pubLast
	a.chatView.rowSnaps = make(map[string]chatRowSnapshot)
	midKey := a.chatView.model.Rows[pubLast].Key
	prevTotal := a.chatView.layout.TotalHeight()
	a.chatView.mu.Unlock()

	a.chatView.OnRowMeasured(midKey, 0, 180)
	app.Advance(0)

	a.chatView.mu.Lock()
	snapsRebuilt := len(a.chatView.rowSnaps)
	sameRange := a.chatView.pubFirst == pubFirst && a.chatView.pubLast == pubLast
	newTotal := a.chatView.layout.TotalHeight()
	a.chatView.mu.Unlock()

	if !sameRange {
		t.Fatalf("expected row height tweak to stay within [%d..%d]", pubFirst, pubLast)
	}
	if snapsRebuilt != 0 {
		t.Fatalf("fast-path publishWindow unexpectedly rebuilt %d row snapshots", snapsRebuilt)
	}
	if gotSig := a.chatView.totalHSig.GetUntracked(); gotSig != newTotal || newTotal == prevTotal {
		t.Fatalf("totalHSig = %v, layout.TotalHeight = %v (prev %v)", gotSig, newTotal, prevTotal)
	}

	// Scrolling far enough to shift the window must take the full path and repopulate rowSnaps.
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: newTotal},
		Size:        core.Size{Width: 600, Height: 500},
	})
	a.chatView.mu.Lock()
	shiftedFirst := a.chatView.pubFirst
	snapsAfterShift := len(a.chatView.rowSnaps)
	a.chatView.mu.Unlock()
	if shiftedFirst != 0 || snapsAfterShift == 0 {
		t.Fatalf("window shift to top failed full publish: pubFirst=%d rowSnaps=%d", shiftedFirst, snapsAfterShift)
	}
}

func TestChatViewAsyncRestoreSetsOffsetSoPlatformClampIsNoUserScroll(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!async-offset:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		for i := range 30 {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid,
				Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(time.Duration(i) * time.Minute),
				Body: fmt.Sprintf("message %d", i),
			})
		}
		// The saved anchor is older than the loaded window, so restoring it waits for a load.
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m29", Timestamp: t0.Add(29 * time.Minute), ScrollAnchorID: "$older"}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	cv.loadMessageContextFn = func(context.Context, id.RoomID, id.EventID) bool {
		<-release
		return false
	}
	var root *core.Scope
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root = cx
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

	if cv.IsRestored() {
		t.Fatal("restore finished before the anchor loaded")
	}
	cv.mu.Lock()
	expected, y := cv.hasExpectedY, cv.expectedY
	totalH := cv.layout.TotalHeight()
	cv.mu.Unlock()
	if !expected {
		t.Fatal("the first install of a timeline set no offset")
	}
	// The platform reports the offset it was told, clamped to the new content.
	cv.OnScroll(root, core.ScrollEvent{Offset: core.Point{Y: y}, ContentSize: core.Size{Height: totalH}, Size: core.Size{Width: 800, Height: 600}})
	if cv.IsRestored() {
		t.Fatal("the platform's report cancelled the pending restore as a user scroll")
	}
}

func TestChatViewMomentumDefersStoreSplicesAndSuppressesScrollTo(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!momentum:example.org")
	raw := make([]*state.Message, 60)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$mm%d", i)),
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:       fmt.Sprintf("momentum msg %d", i),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Momentum", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = raw
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Settle()

	// Scroll to the middle, then begin momentum coasting.
	a.chatView.ScrollToIndexAt(30, 0, 0, false, false)
	app.Settle()
	a.chatView.OnMomentumStart()
	app.Advance(0)

	if !a.chatView.IsMotionHeld() {
		t.Fatal("expected IsMotionHeld() during momentum")
	}
	beforeScrolls := len(app.Find("id:chat-timeline-scroll").Scrolls)
	beforeLen := a.chatView.model.Len()

	// Capture top reading anchor before momentum ends, then release momentum.
	_, anchorID, anchorOff, ok := a.chatView.TopPosition()
	if !ok || anchorID == "" {
		t.Fatal("missing top anchor before momentum end")
	}

	// Prepend older history and append a live message during momentum: both must wait.
	st.WithLock(func(s *state.Store) {
		older := []*state.Message{
			{EventID: "$older1", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(-10 * time.Minute), Body: "older 1"},
			{EventID: "$older2", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(-5 * time.Minute), Body: "older 2"},
		}
		newer := &state.Message{EventID: "$newer1", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(305 * time.Minute), Body: "newer 1"}
		s.Timelines[rid] = append(older, append(s.Timelines[rid], newer)...)
		s.TimelineRev[rid]++
	})
	a.NotifyStateChanged()
	app.Advance(0)

	if got := a.chatView.model.Len(); got != beforeLen {
		t.Fatalf("model spliced mid-momentum: len=%d, want %d", got, beforeLen)
	}
	if got := len(app.Find("id:chat-timeline-scroll").Scrolls); got != beforeScrolls {
		t.Fatalf("programmatic ScrollTo fired during momentum: %d -> %d", beforeScrolls, got)
	}

	a.chatView.OnMomentumEnd()
	app.Settle()

	if a.chatView.IsMotionHeld() {
		t.Fatal("IsMotionHeld() stayed true after OnMomentumEnd")
	}
	if got := a.chatView.model.Len(); got != beforeLen+3 {
		t.Fatalf("deferred splices did not flush after momentum: len=%d, want %d", got, beforeLen+3)
	}
	_, afterID, afterOff, ok := a.chatView.TopPosition()
	if !ok || afterID != anchorID || math.Abs(float64(afterOff-anchorOff)) > 1 {
		t.Fatalf("reading anchor moved after momentum flush: (%q, %.1f) -> (%q, %.1f)", anchorID, anchorOff, afterID, afterOff)
	}

	// Also verify a row measurement mid-momentum never issues programmatic ScrollTo.
	a.chatView.OnMomentumStart()
	scrollsBeforeMeasure := len(app.Find("id:chat-timeline-scroll").Scrolls)
	a.chatView.OnRowMeasured("$mm25", 0, 220)
	app.Advance(0)
	if got := len(app.Find("id:chat-timeline-scroll").Scrolls); got != scrollsBeforeMeasure {
		t.Fatalf("row measurement fired ScrollTo during momentum: %d -> %d", scrollsBeforeMeasure, got)
	}
	a.chatView.OnMomentumEnd()
}

func TestChatViewScrollbarDragFreezesTotalHeightAndPaginatesInBackground(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!dragfreeze:example.org")
	raw := make([]*state.Message, 80)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$df%d", i)),
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:       fmt.Sprintf("drag msg %d", i),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DragFreeze", HistoryStart: state.HistoryMore}
		s.Timelines[rid] = raw
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Settle()
	loadCalls := 0
	a.chatView.SetOnLoadMoreAtStart(func(id.RoomID) { loadCalls++ })

	frozenTotal := a.chatView.totalHSig.GetUntracked()
	if frozenTotal <= 0 {
		t.Fatal("expected positive initial totalHSig")
	}

	// Start dragging the scrollbar thumb and move near the top.
	a.chatView.OnDragStart(rid)
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 20},
		ContentSize: core.Size{Width: 600, Height: frozenTotal},
		Size:        core.Size{Width: 600, Height: 500},
	})
	app.Advance(0)

	// Background pagination starts during drag.
	if loadCalls == 0 {
		t.Fatal("expected OnLoadMoreAtStart to trigger in background while dragging near top")
	}

	// Row height measurements during drag must NOT mutate totalHSig (no thumb slip).
	a.chatView.OnRowMeasured("$df2", 0, 260)
	app.Advance(0)
	if got := a.chatView.totalHSig.GetUntracked(); got != frozenTotal {
		t.Fatalf("totalHSig mutated during scrollbar drag: %.1f -> %.1f", frozenTotal, got)
	}

	// Releasing the drag unfreezes totalHSig to the updated Fenwick total height.
	a.chatView.OnDragEnd(rid, core.ScrollEvent{Offset: core.Point{Y: 20}, ContentSize: core.Size{Height: frozenTotal}, Size: core.Size{Height: 500}})
	app.Advance(0)
	wantTotal := a.chatView.layout.TotalHeight()
	if got := a.chatView.totalHSig.GetUntracked(); got != wantTotal || wantTotal == frozenTotal {
		t.Fatalf("totalHSig did not unfreeze after drag end: got %.1f, want %.1f (frozen %.1f)", got, wantTotal, frozenTotal)
	}
}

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

func TestChatViewRoomSwitchCachesMeasuredHeightsAndCJKWeights(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	roomA := id.RoomID("!cacheA:example.org")
	roomB := id.RoomID("!cacheB:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}
		for i := range 20 {
			s.Timelines[roomA] = append(s.Timelines[roomA], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$a%d", i)),
				RoomID:     roomA,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
				Body:       fmt.Sprintf("Room A message %d", i),
			})
			s.Timelines[roomB] = append(s.Timelines[roomB], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$b%d", i)),
				RoomID:     roomB,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  t0.Add(time.Duration(i) * 5 * time.Minute),
				Body:       fmt.Sprintf("Room B message %d", i),
			})
		}
		s.TimelineRev[roomA] = 1
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Settle()

	// Record a distinctive measured height for a row in Room A, switch to Room B, then back to Room A.
	a.chatView.OnRowMeasured("$a19", 0, 142)
	a.selectRoom(roomB)
	app.Settle()
	a.selectRoom(roomA)
	app.Advance(0)

	a.chatView.mu.Lock()
	cachedH, ok := a.chatView.roomHeights[roomA].heights["$a19"]
	a.chatView.mu.Unlock()
	if !ok || cachedH != 142 {
		t.Fatalf("Room A height cache missing $a19=142: ok=%v got=%v", ok, cachedH)
	}

	// Verify CJK wide runes count as 2 columns in height estimation.
	l := newChatLayout()
	l.SetViewport(400, 600)
	asciiRow := chatRow{Kind: chatRowMessage, Msg: &state.Message{Body: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}
	cjkRow := chatRow{Kind: chatRowMessage, Msg: &state.Message{Body: "中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文中文"}}
	if l.estimateChatRowHeight(cjkRow) <= l.estimateChatRowHeight(asciiRow) {
		t.Fatalf("expected CJK row estimate (%.1f) > same-rune-count ASCII estimate (%.1f)",
			l.estimateChatRowHeight(cjkRow), l.estimateChatRowHeight(asciiRow))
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

	// While waiting for /context, totalHSig must stay 0 (no crawling scrollbar) and restoredSig false.
	if a.chatView.IsRestoredSig() {
		t.Fatal("expected IsRestoredSig() == false while anchor /context is loading")
	}
	if got := a.chatView.totalHSig.GetUntracked(); got != 0 {
		t.Fatalf("totalHSig = %.1f while restoring, want 0", got)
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
