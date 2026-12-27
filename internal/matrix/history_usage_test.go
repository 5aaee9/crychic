// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

func insertTestRoomEvent(t *testing.T, svc *Service, ev *database.Event, inTimeline bool) database.EventRowID {
	t.Helper()
	ctx := t.Context()
	rowID, err := svc.client.DB.Event.Upsert(ctx, ev)
	if err != nil {
		t.Fatalf("upsert event %s: %v", ev.ID, err)
	}
	if inTimeline {
		if _, err := svc.client.DB.Timeline.Append(ctx, ev.RoomID, []database.EventRowID{rowID}); err != nil {
			t.Fatalf("append timeline %s: %v", ev.ID, err)
		}
	}
	return rowID
}

func TestHistoryCacheUsageAndClearRoom(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := t.Context()
	db := svc.client.DB

	roomA, roomB := id.RoomID("!histA:example.org"), id.RoomID("!histB:example.org")
	for _, rid := range []id.RoomID{roomA, roomB} {
		if err := db.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
		if err := db.Timeline.SetLeadingGap(ctx, rid, "tok_old"); err != nil {
			t.Fatal(err)
		}
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[roomA] = &state.Room{ID: roomA, Name: "A", HistoryStart: state.HistoryReached, Preview: state.MessagePreview{Kind: state.PreviewText, Text: "hi"}}
		st.Rooms[roomB] = &state.Room{ID: roomB, Name: "B", HistoryStart: state.HistoryReached}
		st.Timelines[roomA] = []*state.Message{{EventID: "$a1", Body: "hello"}}
	})

	// State event and unsent local echo must not be counted or deleted.
	emptyKey := ""
	stateRow := insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    roomA,
		ID:        "$stateA",
		Sender:    inviteSelf,
		Type:      event.StateRoomName.Type,
		StateKey:  &emptyKey,
		Timestamp: jsontime.UnixMilliNow(),
		Content:   jsontext.Value(`{"name":"Room A"}`),
		Unsigned:  jsontext.Value("{}"),
	}, false)
	if err := db.CurrentState.Set(ctx, roomA, event.StateRoomName, "", stateRow, ""); err != nil {
		t.Fatal(err)
	}
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    roomA,
		ID:        "~local-echo-1",
		Sender:    inviteSelf,
		Type:      event.EventMessage.Type,
		Timestamp: jsontime.UnixMilliNow(),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"sending"}`),
		Unsigned:  jsontext.Value("{}"),
	}, false)

	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    roomA,
		ID:        "$a1",
		Sender:    inviteSelf,
		Type:      event.EventMessage.Type,
		Timestamp: jsontime.UnixMilliNow(),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"small"}`),
		Unsigned:  jsontext.Value("{}"),
	}, true)
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    roomB,
		ID:        "$b1",
		Sender:    inviteSelf,
		Type:      event.EventMessage.Type,
		Timestamp: jsontime.UnixMilliNow(),
		Content:   jsontext.Value(fmt.Sprintf(`{"msgtype":"m.text","body":"%s"}`, strings.Repeat("x", 200))),
		Unsigned:  jsontext.Value("{}"),
	}, true)

	usage, err := svc.HistoryCacheUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Total.Count != 2 || len(usage.Rooms) != 2 {
		t.Fatalf("usage = %+v, want 2 messages across 2 rooms", usage)
	}
	if usage.Rooms[0].RoomID != roomB || usage.Rooms[1].RoomID != roomA {
		t.Fatalf("rooms order = %+v, want roomB largest first", usage.Rooms)
	}

	freed, err := svc.ClearRoomHistory(ctx, roomA)
	if err != nil {
		t.Fatal(err)
	}
	if freed != usage.Rooms[1].Bytes {
		t.Fatalf("freed = %d, want %d", freed, usage.Rooms[1].Bytes)
	}

	// State event, local echo, and roomB remain untouched.
	if ev, err := db.Event.GetByID(ctx, roomA, "$stateA"); err != nil || ev == nil {
		t.Fatalf("state event missing after ClearRoomHistory: ev=%v err=%v", ev, err)
	}
	if ev, err := db.Event.GetByID(ctx, roomA, "~local-echo-1"); err != nil || ev == nil {
		t.Fatalf("local echo missing after ClearRoomHistory: ev=%v err=%v", ev, err)
	}
	if ev, err := db.Event.GetByID(ctx, roomA, "$a1"); err != nil || ev != nil {
		t.Fatalf("cleared event still present: ev=%v err=%v", ev, err)
	}
	hasChunks, err := db.Timeline.HasAnyChunks(ctx, roomA)
	if err != nil || hasChunks {
		t.Fatalf("roomA hasChunks = %v, err=%v; want false", hasChunks, err)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[roomA]) != 0 {
			t.Fatalf("in-memory timeline for roomA not cleared")
		}
		if st.Rooms[roomA].HistoryStart != state.HistoryMore {
			t.Fatalf("HistoryStart = %v, want HistoryMore", st.Rooms[roomA].HistoryStart)
		}
		if st.Rooms[roomA].Preview.HasContent() {
			t.Fatalf("Preview not cleared: %+v", st.Rooms[roomA].Preview)
		}
	})

	// ClearAllHistory wipes remaining clearable events and keeps state/echoes.
	freedAll, err := svc.ClearAllHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if freedAll != usage.Rooms[0].Bytes {
		t.Fatalf("ClearAllHistory freed = %d, want %d", freedAll, usage.Rooms[0].Bytes)
	}
	stats, err := svc.HistoryStats(ctx)
	if err != nil || stats.Count != 0 || stats.Bytes != 0 {
		t.Fatalf("HistoryStats after ClearAllHistory = %+v, err=%v; want zero", stats, err)
	}
	if ev, err := db.Event.GetByID(ctx, roomA, "$stateA"); err != nil || ev == nil {
		t.Fatalf("state event missing after ClearAllHistory: ev=%v err=%v", ev, err)
	}
}

func TestPruneHistoryOlderThanKeepsMin50RelationsAndLeftRooms(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := t.Context()
	db := svc.client.DB

	joinedRoom := id.RoomID("!joined:example.org")
	leftRoom := id.RoomID("!left:example.org")
	for _, rid := range []id.RoomID{joinedRoom, leftRoom} {
		if err := db.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
		if err := db.Timeline.SetLeadingGap(ctx, rid, "tok_initial"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Room.Exec(ctx, "INSERT INTO left_room (room_id) VALUES ($1)", leftRoom); err != nil {
		t.Fatal(err)
	}

	oldTS := jsontime.UM(time.Now().Add(-90 * 24 * time.Hour))
	recentTS := jsontime.UM(time.Now().Add(-24 * time.Hour))

	// Insert 60 old messages + 2 recent messages in joinedRoom.
	// Index 1..12 are older than the newest 50; 13..62 are in the newest 50.
	var memMsgs []*state.Message
	for i := 1; i <= 60; i++ {
		eid := id.EventID(fmt.Sprintf("$old%d", i))
		insertTestRoomEvent(t, svc, &database.Event{
			RoomID:    joinedRoom,
			ID:        eid,
			Sender:    inviteSelf,
			Type:      event.EventMessage.Type,
			Timestamp: oldTS,
			Content:   jsontext.Value(fmt.Sprintf(`{"msgtype":"m.text","body":"old message %d"}`, i)),
			Unsigned:  jsontext.Value("{}"),
		}, true)
		memMsgs = append(memMsgs, &state.Message{EventID: eid})
	}
	// Add an edit and reaction targeting $old20 (inside the newest 50 kept).
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:       joinedRoom,
		ID:           "$edit20",
		Sender:       inviteSelf,
		Type:         event.EventMessage.Type,
		Timestamp:    oldTS,
		RelatesTo:    "$old20",
		RelationType: event.RelReplace,
		Content:      jsontext.Value(`{"msgtype":"m.text","body":"* edited","m.new_content":{"msgtype":"m.text","body":"edited"}}`),
		Unsigned:     jsontext.Value("{}"),
	}, false)
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:       joinedRoom,
		ID:           "$react20",
		Sender:       inviteSelf,
		Type:         event.EventReaction.Type,
		Timestamp:    oldTS,
		RelatesTo:    "$old20",
		RelationType: event.RelAnnotation,
		Content:      jsontext.Value(`{"m.relates_to":{"rel_type":"m.annotation","event_id":"$old20","key":"👍"}}`),
		Unsigned:     jsontext.Value("{}"),
	}, false)

	// Recent message #61 and #62; #62 is a thread reply pointing to $old1 (oldest),
	// so $old1 must be preserved as its thread root.
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    joinedRoom,
		ID:        "$recent1",
		Sender:    inviteSelf,
		Type:      event.EventMessage.Type,
		Timestamp: recentTS,
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"recent 1"}`),
		Unsigned:  jsontext.Value("{}"),
	}, true)
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:       joinedRoom,
		ID:           "$recentThreadReply",
		Sender:       inviteSelf,
		Type:         event.EventMessage.Type,
		Timestamp:    recentTS,
		RelatesTo:    "$old1",
		RelationType: event.RelThread,
		Content:      jsontext.Value(`{"msgtype":"m.text","body":"reply in thread"}`),
		Unsigned:     jsontext.Value("{}"),
	}, true)
	memMsgs = append(memMsgs, &state.Message{EventID: "$recent1"}, &state.Message{EventID: "$recentThreadReply"})

	// Archived left room holds 5 old messages; automatic pruning must skip it.
	for i := 1; i <= 5; i++ {
		insertTestRoomEvent(t, svc, &database.Event{
			RoomID:    leftRoom,
			ID:        id.EventID(fmt.Sprintf("$left%d", i)),
			Sender:    inviteSelf,
			Type:      event.EventMessage.Type,
			Timestamp: oldTS,
			Content:   jsontext.Value(`{"msgtype":"m.text","body":"archived"}`),
			Unsigned:  jsontext.Value("{}"),
		}, true)
	}

	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[joinedRoom] = &state.Room{ID: joinedRoom, Name: "Joined", HistoryStart: state.HistoryReached}
		st.Timelines[joinedRoom] = memMsgs
	})

	freed, err := svc.PruneHistoryOlderThan(ctx, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if freed <= 0 {
		t.Fatalf("expected positive freed bytes, got %d", freed)
	}

	// $old2..$old12 (11 messages) should be pruned; $old1 kept as thread root; $old13..$old60 + 2 recent kept.
	for i := 2; i <= 12; i++ {
		eid := id.EventID(fmt.Sprintf("$old%d", i))
		if ev, err := db.Event.GetByID(ctx, joinedRoom, eid); err != nil || ev != nil {
			t.Fatalf("expected %s to be pruned, got ev=%v err=%v", eid, ev, err)
		}
	}
	for _, mustKeep := range []id.EventID{"$old1", "$old13", "$old20", "$edit20", "$react20", "$old60", "$recent1", "$recentThreadReply"} {
		if ev, err := db.Event.GetByID(ctx, joinedRoom, mustKeep); err != nil || ev == nil {
			t.Fatalf("expected %s to be kept, got ev=%v err=%v", mustKeep, ev, err)
		}
	}
	for i := 1; i <= 5; i++ {
		eid := id.EventID(fmt.Sprintf("$left%d", i))
		if ev, err := db.Event.GetByID(ctx, leftRoom, eid); err != nil || ev == nil {
			t.Fatalf("left_room event %s should not be pruned", eid)
		}
	}

	joinedHead, err := db.Timeline.GetHeadChunk(ctx, joinedRoom)
	if err != nil || joinedHead == nil || joinedHead.Kind != database.ChunkKindGap || joinedHead.PrevBatch != database.PrevBatchPruned {
		t.Fatalf("joinedRoom head chunk = %+v, err=%v; want gap with %q", joinedHead, err, database.PrevBatchPruned)
	}
	leftHead, err := db.Timeline.GetHeadChunk(ctx, leftRoom)
	if err != nil || leftHead == nil || leftHead.Kind != database.ChunkKindGap || leftHead.PrevBatch != "tok_initial" {
		t.Fatalf("leftRoom head chunk = %+v, err=%v; want gap with tok_initial", leftHead, err)
	}

	svc.store.WithRLock(func(st *state.Store) {
		if st.Rooms[joinedRoom].HistoryStart != state.HistoryMore {
			t.Fatalf("HistoryStart = %v, want HistoryMore", st.Rooms[joinedRoom].HistoryStart)
		}
		if len(st.Timelines[joinedRoom]) != 51 {
			t.Fatalf("in-memory timeline len = %d, want 51", len(st.Timelines[joinedRoom]))
		}
	})
}

func TestPaginateServerResolvesPrevBatchPrunedViaContext(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var contextCalls int
	var messagesFrom []string
	roomID := id.RoomID("!pruned:example.org")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/context/"):
			mu.Lock()
			contextCalls++
			mu.Unlock()
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": "tok_from_context",
				"end":   "tok_end",
				"event": map[string]any{
					"type":             "m.room.message",
					"event_id":         "$kept_oldest",
					"room_id":          roomID,
					"sender":           "@bob:example.org",
					"origin_server_ts": 1700000002000,
					"content":          map[string]any{"msgtype": "m.text", "body": "kept"},
				},
				"events_before": []any{},
				"events_after":  []any{},
			})
		case strings.HasSuffix(r.URL.Path, "/messages"):
			mu.Lock()
			messagesFrom = append(messagesFrom, r.URL.Query().Get("from"))
			mu.Unlock()
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": "tok_from_context",
				"end":   "tok_older",
				"chunk": []map[string]any{{
					"type":             "m.room.message",
					"event_id":         "$restored_old",
					"room_id":          roomID,
					"sender":           "@bob:example.org",
					"origin_server_ts": 1700000001000,
					"content":          map[string]any{"msgtype": "m.text", "body": "restored"},
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
		}
	})

	svc := newHicliTestService(t, handler)
	ctx := t.Context()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatal(err)
	}
	if err := db.Timeline.SetLeadingGap(ctx, roomID, database.PrevBatchPruned); err != nil {
		t.Fatal(err)
	}
	insertTestRoomEvent(t, svc, &database.Event{
		RoomID:    roomID,
		ID:        "$kept_oldest",
		Sender:    "@bob:example.org",
		Type:      event.EventMessage.Type,
		Timestamp: jsontime.UM(time.UnixMilli(1700000002000)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"kept"}`),
		Unsigned:  jsontext.Value("{}"),
	}, true)

	resp, err := svc.client.PaginateServer(ctx, roomID, database.TimelinePos{}, 20, false)
	if err != nil {
		t.Fatalf("PaginateServer failed: %v", err)
	}
	if len(resp.Events) != 1 || resp.Events[0].ID != "$restored_old" {
		t.Fatalf("PaginateServer events = %+v, want [$restored_old]", resp.Events)
	}
	mu.Lock()
	defer mu.Unlock()
	if contextCalls != 1 {
		t.Fatalf("context calls = %d, want 1", contextCalls)
	}
	if len(messagesFrom) != 1 || messagesFrom[0] != "tok_from_context" {
		t.Fatalf("messages from = %v, want [tok_from_context]", messagesFrom)
	}
	head, err := db.Timeline.GetHeadChunk(ctx, roomID)
	if err != nil || head == nil || head.Kind != database.ChunkKindGap || head.PrevBatch != "tok_older" {
		t.Fatalf("head chunk after paginate = %+v, err=%v; want gap tok_older", head, err)
	}
}
