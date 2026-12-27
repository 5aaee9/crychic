// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestReadPositionsDBRoundTrip(t *testing.T) {
	t.Parallel()
	db, _ := openMatrixTestDB(t, t.TempDir()+"/matrix.db")
	ctx := context.Background()

	rid1 := id.RoomID("!r1:example.org")
	rid2 := id.RoomID("!r2:example.org")
	ts1 := time.UnixMilli(1700000001000)
	ts2 := time.UnixMilli(1700000002000)

	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1", Timestamp: ts1}); err != nil {
		t.Fatalf("save rid1: %v", err)
	}
	if err := saveReadPositionDB(ctx, db, rid2, state.ReadPosition{EventID: "$ev2", Timestamp: ts2, ScrollAnchorID: "$old2", ScrollAnchorOffset: 18.5}); err != nil {
		t.Fatalf("save rid2: %v", err)
	}
	// Upsert rid1 to a newer event with a scroll anchor and pixel offset.
	ts1New := time.UnixMilli(1700000005000)
	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1b", Timestamp: ts1New, ScrollAnchorID: "$anchor1", ScrollAnchorOffset: 42.25}); err != nil {
		t.Fatalf("update rid1: %v", err)
	}

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("loaded %d positions, want 2", len(loaded))
	}
	if loaded[rid1].EventID != "$ev1b" || loaded[rid1].Timestamp.UnixMilli() != ts1New.UnixMilli() || loaded[rid1].ScrollAnchorID != "$anchor1" || loaded[rid1].ScrollAnchorOffset != 42.25 {
		t.Fatalf("rid1 = %+v, want $ev1b @ %v anchor $anchor1 offset 42.25", loaded[rid1], ts1New)
	}
	if loaded[rid2].EventID != "$ev2" || loaded[rid2].Timestamp.UnixMilli() != ts2.UnixMilli() || loaded[rid2].ScrollAnchorID != "$old2" || loaded[rid2].ScrollAnchorOffset != 18.5 {
		t.Fatalf("rid2 = %+v, want $ev2 @ %v anchor $old2 offset 18.5", loaded[rid2], ts2)
	}

	if err := clearReadPositionsDB(ctx, db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	loaded, err = loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load after clear: %v", err)
	}
	if len(loaded) != 0 {
		t.Fatalf("expected 0 positions after clear, got %d", len(loaded))
	}
}

func TestEarliestTimelinePosIncludesNegativeAndRanks(t *testing.T) {
	t.Parallel()
	msgs := []*state.Message{
		{EventID: "$a", TimelinePos: state.TimelinePos{Rank: 0, Seq: -42}},
		{EventID: "$b", TimelinePos: state.TimelinePos{Rank: -1, Seq: 5}},
		{EventID: "$c", TimelinePos: state.TimelinePos{}},
		{EventID: "$d", TimelinePos: state.TimelinePos{Rank: 0, Seq: 10}},
	}
	got, ok := earliestTimelinePos(msgs)
	want := database.TimelinePos{Rank: -1, Seq: 5}
	if !ok || got != want {
		t.Fatalf("earliestTimelinePos = (%+v, %v), want (%+v, true)", got, ok, want)
	}
	if _, ok := earliestTimelinePos([]*state.Message{{EventID: "$p", TimelinePos: state.TimelinePos{}}}); ok {
		t.Fatal("expected ok=false when only zero TimelinePos values are present")
	}
}

func TestServiceQueueAndFlushReadPositions(t *testing.T) {
	t.Parallel()
	db, _ := openMatrixTestDB(t, t.TempDir()+"/matrix.db")
	ctx := context.Background()

	svc := &Service{sqlDB: db}
	svc.timeline.saves.delay = time.Hour
	r1 := id.RoomID("!r1:example.org")
	r2 := id.RoomID("!r2:example.org")
	ts := time.UnixMilli(1700000009000)

	// Debounced write stays queued until flushed, coalescing newer values.
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$old", Timestamp: ts}, false)
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$new", Timestamp: ts, ScrollAnchorID: "$a1", ScrollAnchorOffset: 12.5}, false)
	svc.QueueReadPosition(r2, state.ReadPosition{EventID: "$e2", Timestamp: ts}, false)
	svc.FlushReadPositions()

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded[r1]; got.EventID != "$new" || got.ScrollAnchorID != "$a1" || got.ScrollAnchorOffset != 12.5 {
		t.Fatalf("r1 = %+v, want $new with anchor $a1 @ 12.5", got)
	}
	if got := loaded[r2]; got.EventID != "$e2" {
		t.Fatalf("r2 = %+v, want $e2", got)
	}
}

func TestMarkReadUsesConfiguredReceiptType(t *testing.T) {
	t.Parallel()
	if got := (&Service{}).readReceiptType(); got != event.ReceiptTypeRead {
		t.Fatalf("nil prefs readReceiptType = %q, want %q", got, event.ReceiptTypeRead)
	}

	ctx := context.Background()
	_, hicliDB := openMatrixTestDB(t, t.TempDir()+"/matrix.db")

	const roomID = id.RoomID("!priv:example.org")
	const eventID = id.EventID("$evt1")
	if err := hicliDB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatalf("create room row: %v", err)
	}

	reqs := make(chan map[string]string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]string
		_ = json.Unmarshal(body, &payload)
		reqs <- payload
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}

	ps := config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
	svc := &Service{
		prefs: ps,
		client: &hicli.HiClient{
			Client:  cli,
			DB:      hicliDB,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}

	// Default preference sends public m.read receipt.
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		if got["m.read"] != string(eventID) || got["m.read.private"] != "" || got["m.fully_read"] != string(eventID) {
			t.Fatalf("public read markers = %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for public read marker request")
	}

	// Enabling private read receipts switches to m.read.private.
	ps.Save(func(p *config.AccountPreferences) { p.PrivateReadReceipts = true })
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		if got["m.read.private"] != string(eventID) || got["m.read"] != "" || got["m.fully_read"] != string(eventID) {
			t.Fatalf("private read markers = %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for private read marker request")
	}

	// Re-entering an already read room sends nothing.
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		t.Fatalf("repeated receipt sent again: %v", got)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestApplyReceiptsLockedHandlesPrivateReceipts(t *testing.T) {
	t.Parallel()
	const roomID = id.RoomID("!room:example.org")
	const ownUser = id.UserID("@me:example.org")
	const otherUser = id.UserID("@alice:example.org")
	const evtID = id.EventID("$m1")

	st := state.NewStore()
	st.Account.UserID = ownUser
	st.Timelines[roomID] = []*state.Message{{
		EventID:     evtID,
		TimelinePos: state.TimelinePos{Rank: 0, Seq: 1},
		Sender:      otherUser,
		Body:        "hi",
	}}

	svc := &Service{store: st, roomState: testRoomState(nil)}
	svc.applyReceiptsLocked(st, roomID, map[id.EventID][]*database.Receipt{
		evtID: {
			{UserID: ownUser, EventID: evtID, ReceiptType: event.ReceiptTypeReadPrivate, Timestamp: jsontime.UnixMilliNow(), TimelinePos: database.TimelinePos{Rank: 0, Seq: 1}},
			{UserID: otherUser, EventID: evtID, ReceiptType: event.ReceiptTypeRead, Timestamp: jsontime.UnixMilliNow(), TimelinePos: database.TimelinePos{Rank: 0, Seq: 1}},
		},
	})

	roomMap := st.ReadReceipts[roomID]
	if len(roomMap) != 1 || roomMap[otherUser].EventID != evtID || roomMap[otherUser].TimelinePos != (state.TimelinePos{Rank: 0, Seq: 1}) {
		t.Fatalf("store receipts = %+v, want only %s@%s", roomMap, otherUser, evtID)
	}

	// Chunk rank rebalance must remap ReadReceipts and bump ReceiptsRev.
	revBefore := st.ReceiptsRev[roomID]
	svc.applyTimelineRebalanced(&jsoncmd.TimelineRebalanced{
		RoomID:  roomID,
		RankMap: map[int64]int64{0: 10},
	})
	if got := st.ReadReceipts[roomID][otherUser].TimelinePos; got != (state.TimelinePos{Rank: 10, Seq: 1}) {
		t.Fatalf("rebalanced receipt pos = %+v, want {10 1}", got)
	}
	if st.ReceiptsRev[roomID] <= revBefore {
		t.Fatalf("ReceiptsRev did not advance after rebalance: %d -> %d", revBefore, st.ReceiptsRev[roomID])
	}
}
