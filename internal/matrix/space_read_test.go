// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

const spaceReadSelf = id.UserID("@me:example.org")

func newSpaceReadTestService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = spaceReadSelf })
	return svc
}

type spaceReadRequest struct {
	room string
	kind string
	body map[string]any
}

func appendSpaceReadEvent(t *testing.T, db *database.Database, roomID id.RoomID, eventID id.EventID, ts time.Time) {
	t.Helper()
	rowID, err := db.Event.Upsert(context.Background(), &database.Event{
		RoomID:     roomID,
		ID:         eventID,
		Sender:     "@alice:example.org",
		Type:       "m.room.message",
		Timestamp:  jsontime.UM(ts),
		Content:    jsontext.Value(`{"msgtype":"m.text","body":"hi"}`),
		Unsigned:   jsontext.Value(`{}`),
		Reactions:  map[string]int{},
		UnreadType: database.UnreadTypeNormal,
	})
	if err != nil {
		t.Fatalf("store %s: %v", eventID, err)
	}
	if _, err := db.Timeline.Append(context.Background(), roomID, []database.EventRowID{rowID}); err != nil {
		t.Fatalf("append %s: %v", eventID, err)
	}
}

func recordSpaceReadRequest(r *http.Request) (spaceReadRequest, bool) {
	path, err := url.PathUnescape(r.URL.EscapedPath())
	if err != nil {
		return spaceReadRequest{}, false
	}
	_, rest, ok := strings.Cut(path, "/rooms/")
	if !ok {
		return spaceReadRequest{}, false
	}
	room, tail, ok := strings.Cut(rest, "/")
	if !ok {
		return spaceReadRequest{}, false
	}
	body, _ := io.ReadAll(r.Body)
	var decoded map[string]any
	_ = json.Unmarshal(body, &decoded)
	switch {
	case tail == "read_markers":
		return spaceReadRequest{room: room, kind: "markers", body: decoded}, true
	case tail == "account_data/m.marked_unread":
		return spaceReadRequest{room: room, kind: "marked_unread", body: decoded}, true
	default:
		return spaceReadRequest{}, false
	}
}

func TestMarkSpaceReadMarksJoinedRoomsInSpaceAndSubspaces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu   sync.Mutex
		reqs []spaceReadRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if req, ok := recordSpaceReadRequest(r); ok {
			mu.Lock()
			reqs = append(reqs, req)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)

	spaceID := id.RoomID("!space:example.org")
	subID := id.RoomID("!sub:example.org")
	direct := id.RoomID("!direct:example.org")
	nested := id.RoomID("!nested:example.org")
	unrelated := id.RoomID("!unrelated:example.org")
	alreadyRead := id.RoomID("!read:example.org")
	for _, rid := range []id.RoomID{spaceID, subID, direct, nested, unrelated, alreadyRead} {
		if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
	}
	now := time.UnixMilli(1700000000000)
	appendSpaceReadEvent(t, svc.client.DB, direct, "$direct", now)
	appendSpaceReadEvent(t, svc.client.DB, nested, "$nested", now)
	appendSpaceReadEvent(t, svc.client.DB, unrelated, "$unrelated", now)
	appendSpaceReadEvent(t, svc.client.DB, alreadyRead, "$read", now)

	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[spaceID] = &state.Room{ID: spaceID, IsSpace: true}
		st.Rooms[subID] = &state.Room{ID: subID, IsSpace: true}
		st.Rooms[direct] = &state.Room{ID: direct, UnreadMessages: 1, UnreadNotifs: 1, UnreadMainMessages: 1}
		st.Rooms[nested] = &state.Room{ID: nested, UnreadMessages: 1, MarkedUnread: true}
		st.Rooms[unrelated] = &state.Room{ID: unrelated, UnreadMessages: 1}
		st.Rooms[alreadyRead] = &state.Room{ID: alreadyRead}
		st.SpaceEdges[spaceID] = []id.RoomID{subID, direct, alreadyRead}
		st.SpaceEdges[subID] = []id.RoomID{nested}
		st.RebuildSpacesLocked()
	})

	result, err := svc.MarkSpaceRead(ctx, spaceID)
	if err != nil {
		t.Fatalf("MarkSpaceRead: %v", err)
	}
	if result.MarkedRooms != 2 || result.FailedRooms != 0 {
		t.Fatalf("result = %+v, want 2 marked", result)
	}

	mu.Lock()
	gotReqs := append([]spaceReadRequest(nil), reqs...)
	mu.Unlock()
	markers := map[id.RoomID]map[string]any{}
	markedClear := map[id.RoomID]map[string]any{}
	for _, req := range gotReqs {
		room := id.RoomID(req.room)
		switch req.kind {
		case "markers":
			markers[room] = req.body
		case "marked_unread":
			markedClear[room] = req.body
		}
	}
	for room, want := range map[id.RoomID]id.EventID{direct: "$direct", nested: "$nested"} {
		body := markers[room]
		if body["m.read"] != string(want) || body["m.fully_read"] != string(want) {
			t.Fatalf("%s markers = %v, want m.read and m.fully_read at %s", room, body, want)
		}
	}
	if len(markers) != 2 {
		t.Fatalf("marker requests = %v, want only the two unread space rooms", markers)
	}
	if len(markedClear) != 1 || markedClear[nested]["unread"] != false {
		t.Fatalf("marked-unread clears = %v, want only the nested room cleared", markedClear)
	}

	var directRoom, nestedRoom, unrelatedRoom state.Room
	var directPos state.ReadPosition
	svc.store.WithRLock(func(st *state.Store) {
		directRoom = *st.Rooms[direct]
		nestedRoom = *st.Rooms[nested]
		unrelatedRoom = *st.Rooms[unrelated]
		directPos = st.ReadPositions[direct]
	})
	if directRoom.IsUnread() || nestedRoom.IsUnread() || nestedRoom.MarkedUnread {
		t.Fatalf("space rooms still unread: direct=%+v nested=%+v", directRoom, nestedRoom)
	}
	if !unrelatedRoom.IsUnread() {
		t.Fatalf("unrelated room = %+v, want still unread", unrelatedRoom)
	}
	if directPos.EventID != "$direct" {
		t.Fatalf("direct read position = %+v, want $direct", directPos)
	}
	for room, want := range map[id.RoomID]id.EventID{direct: "$direct", nested: "$nested"} {
		var evtID id.EventID
		err := svc.sqlDB.QueryRowContext(ctx, `SELECT event_id FROM receipt WHERE room_id = ? AND user_id = ? AND thread_id = ''`, room, spaceReadSelf).Scan(&evtID)
		if err != nil || evtID != want {
			t.Fatalf("%s local receipt = %q, %v; want %s", room, evtID, err, want)
		}
	}
}

func TestMarkSpaceReadMarksHomeAndDMs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)

	spaceID := id.RoomID("!space:example.org")
	spaceRoom := id.RoomID("!space-room:example.org")
	normal := id.RoomID("!normal:example.org")
	dm := id.RoomID("!dm:example.org")
	for _, rid := range []id.RoomID{spaceID, spaceRoom, normal, dm} {
		if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
	}
	now := time.UnixMilli(1700000000000)
	appendSpaceReadEvent(t, svc.client.DB, spaceRoom, "$space", now)
	appendSpaceReadEvent(t, svc.client.DB, normal, "$normal", now)
	appendSpaceReadEvent(t, svc.client.DB, dm, "$dm", now)
	svc.store.WithLock(func(st *state.Store) {
		st.HomeHidesSpaceRooms = true
		st.Rooms[spaceID] = &state.Room{ID: spaceID, IsSpace: true}
		st.Rooms[spaceRoom] = &state.Room{ID: spaceRoom, UnreadMessages: 1}
		st.Rooms[normal] = &state.Room{ID: normal, UnreadMessages: 1}
		st.Rooms[dm] = &state.Room{ID: dm, DMUserID: "@friend:example.org", UnreadMessages: 1}
		st.SpaceEdges[spaceID] = []id.RoomID{spaceRoom}
		st.RebuildSpacesLocked()
	})

	res, err := svc.MarkSpaceRead(ctx, state.SpaceIDDMs)
	if err != nil || res.MarkedRooms != 1 || res.FailedRooms != 0 {
		t.Fatalf("DMs MarkSpaceRead = %+v, %v; want 1 marked", res, err)
	}
	var spaceRoomState, normalState, dmState state.Room
	svc.store.WithRLock(func(st *state.Store) {
		spaceRoomState = *st.Rooms[spaceRoom]
		normalState = *st.Rooms[normal]
		dmState = *st.Rooms[dm]
	})
	if dmState.IsUnread() {
		t.Fatalf("DM still unread: %+v", dmState)
	}
	if !spaceRoomState.IsUnread() || !normalState.IsUnread() {
		t.Fatalf("DMs action changed other rooms: space=%+v normal=%+v", spaceRoomState, normalState)
	}

	res, err = svc.MarkSpaceRead(ctx, state.SpaceIDHome)
	if err != nil || res.MarkedRooms != 1 || res.FailedRooms != 0 {
		t.Fatalf("Home MarkSpaceRead = %+v, %v; want 1 marked", res, err)
	}
	svc.store.WithRLock(func(st *state.Store) {
		spaceRoomState = *st.Rooms[spaceRoom]
		normalState = *st.Rooms[normal]
	})
	if normalState.IsUnread() {
		t.Fatalf("Home room still unread: %+v", normalState)
	}
	if !spaceRoomState.IsUnread() {
		t.Fatalf("hidden space room was marked by Home: %+v", spaceRoomState)
	}
}

func TestSetRoomMarkedUnreadMarksFixedEventAndWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if req, ok := recordSpaceReadRequest(r); ok && req.kind == "markers" {
			started <- struct{}{}
			<-release
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)

	const roomID = id.RoomID("!room:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatal(err)
	}
	appendSpaceReadEvent(t, svc.client.DB, roomID, "$old", time.UnixMilli(1700000000000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[roomID] = &state.Room{ID: roomID, UnreadMessages: 1, UnreadMainMessages: 1, MarkedUnread: true}
		_ = st.AdvanceReadPositionLocked(roomID, &state.Message{EventID: "$old", Timestamp: time.UnixMilli(1700000000000)})
	})

	done := make(chan error, 1)
	go func() { done <- svc.SetRoomMarkedUnread(ctx, roomID, false) }()
	<-started
	select {
	case err := <-done:
		t.Fatalf("SetRoomMarkedUnread returned before the read request finished: %v", err)
	default:
	}

	appendSpaceReadEvent(t, svc.client.DB, roomID, "$new", time.UnixMilli(1700000001000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[roomID].UnreadMessages = 2
		st.Rooms[roomID].UnreadMainMessages = 2
	})
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("SetRoomMarkedUnread: %v", err)
	}

	var room state.Room
	svc.store.WithRLock(func(st *state.Store) { room = *st.Rooms[roomID] })
	if room.UnreadMessages != 1 || room.UnreadMainMessages != 1 || room.MarkedUnread {
		t.Fatalf("room after marking = %+v, want only $new unread", room)
	}
	var receipt id.EventID
	if err := svc.sqlDB.QueryRowContext(ctx, `SELECT event_id FROM receipt WHERE room_id = ? AND user_id = ? AND thread_id = ''`, roomID, spaceReadSelf).Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if receipt != "$old" {
		t.Fatalf("local receipt = %s, want $old", receipt)
	}
}

func TestMarkSpaceReadKeepsMessagesArrivingDuringRequestUnread(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if req, ok := recordSpaceReadRequest(r); ok && req.kind == "markers" {
			started <- struct{}{}
			<-release
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)

	spaceID := id.RoomID("!space:example.org")
	roomID := id.RoomID("!room:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, spaceID); err != nil {
		t.Fatal(err)
	}
	if err := svc.client.DB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatal(err)
	}
	appendSpaceReadEvent(t, svc.client.DB, roomID, "$old", time.UnixMilli(1700000000000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[spaceID] = &state.Room{ID: spaceID, IsSpace: true}
		st.Rooms[roomID] = &state.Room{ID: roomID, UnreadMessages: 1, UnreadMainMessages: 1}
		st.SpaceEdges[spaceID] = []id.RoomID{roomID}
		_ = st.AdvanceReadPositionLocked(roomID, &state.Message{EventID: "$old", Timestamp: time.UnixMilli(1700000000000)})
	})

	done := make(chan struct {
		res SpaceReadResult
		err error
	}, 1)
	go func() {
		res, err := svc.MarkSpaceRead(ctx, spaceID)
		done <- struct {
			res SpaceReadResult
			err error
		}{res, err}
	}()
	<-started
	appendSpaceReadEvent(t, svc.client.DB, roomID, "$new", time.UnixMilli(1700000001000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[roomID].UnreadMessages = 2
		st.Rooms[roomID].UnreadMainMessages = 2
	})
	close(release)
	got := <-done
	if got.err != nil || got.res.FailedRooms != 0 {
		t.Fatalf("MarkSpaceRead = %+v, %v", got.res, got.err)
	}

	var room state.Room
	var pos state.ReadPosition
	svc.store.WithRLock(func(st *state.Store) {
		room = *st.Rooms[roomID]
		pos = st.ReadPositions[roomID]
	})
	if room.UnreadMessages != 1 || room.UnreadMainMessages != 1 {
		t.Fatalf("room unread = %+v, want only $new unread", room)
	}
	if pos.EventID != "$old" {
		t.Fatalf("read position = %+v, want $old", pos)
	}
	var receipt id.EventID
	if err := svc.sqlDB.QueryRowContext(ctx, `SELECT event_id FROM receipt WHERE room_id = ? AND user_id = ? AND thread_id = ''`, roomID, spaceReadSelf).Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if receipt != "$old" {
		t.Fatalf("local receipt = %s, want $old", receipt)
	}
}

func TestMarkSpaceReadReportsPartialFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu   sync.Mutex
		reqs []spaceReadRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, ok := recordSpaceReadRequest(r)
		if ok {
			mu.Lock()
			reqs = append(reqs, req)
			mu.Unlock()
		}
		if ok && req.kind == "markers" && req.room == "!bad:example.org" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN","error":"boom"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)

	spaceID := id.RoomID("!space:example.org")
	good := id.RoomID("!good:example.org")
	bad := id.RoomID("!bad:example.org")
	noEvent := id.RoomID("!noevent:example.org")
	for _, rid := range []id.RoomID{spaceID, good, bad, noEvent} {
		if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
	}
	appendSpaceReadEvent(t, svc.client.DB, good, "$good", time.UnixMilli(1700000000000))
	appendSpaceReadEvent(t, svc.client.DB, bad, "$bad", time.UnixMilli(1700000000000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[spaceID] = &state.Room{ID: spaceID, IsSpace: true}
		st.Rooms[good] = &state.Room{ID: good, UnreadMessages: 1}
		st.Rooms[bad] = &state.Room{ID: bad, UnreadMessages: 1, MarkedUnread: true}
		st.Rooms[noEvent] = &state.Room{ID: noEvent, UnreadMessages: 1}
		st.SpaceEdges[spaceID] = []id.RoomID{good, bad, noEvent}
	})

	res, err := svc.MarkSpaceRead(ctx, spaceID)
	if err != nil {
		t.Fatalf("MarkSpaceRead: %v", err)
	}
	if res.MarkedRooms != 1 || res.FailedRooms != 2 {
		t.Fatalf("result = %+v, want 1 marked and 2 failed", res)
	}
	var goodRoom, badRoom, noEventRoom state.Room
	svc.store.WithRLock(func(st *state.Store) {
		goodRoom = *st.Rooms[good]
		badRoom = *st.Rooms[bad]
		noEventRoom = *st.Rooms[noEvent]
	})
	if goodRoom.IsUnread() {
		t.Fatalf("good room still unread: %+v", goodRoom)
	}
	if !badRoom.IsUnread() || !badRoom.MarkedUnread || !noEventRoom.IsUnread() {
		t.Fatalf("failed rooms changed: bad=%+v noEvent=%+v", badRoom, noEventRoom)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, req := range reqs {
		if req.room == string(bad) && req.kind == "marked_unread" {
			t.Fatal("failed receipt must not clear the marked-unread flag")
		}
		if req.room == string(noEvent) {
			t.Fatalf("room without an event sent a request: %+v", req)
		}
	}
}

func TestMarkSpaceReadUsesPrivateReceipts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bodies := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if req, ok := recordSpaceReadRequest(r); ok && req.kind == "markers" {
			bodies <- req.body
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	svc := newSpaceReadTestService(t, srv.Config.Handler)
	prefs := config.DefaultAccountPreferences()
	prefs.PrivateReadReceipts = true
	svc.prefs = config.NewAccountPrefsStore(nil, "", prefs)

	spaceID := id.RoomID("!space:example.org")
	roomID := id.RoomID("!room:example.org")
	for _, rid := range []id.RoomID{spaceID, roomID} {
		if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
	}
	appendSpaceReadEvent(t, svc.client.DB, roomID, "$evt", time.UnixMilli(1700000000000))
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[spaceID] = &state.Room{ID: spaceID, IsSpace: true}
		st.Rooms[roomID] = &state.Room{ID: roomID, UnreadMessages: 1}
		st.SpaceEdges[spaceID] = []id.RoomID{roomID}
	})
	if res, err := svc.MarkSpaceRead(ctx, spaceID); err != nil || res.MarkedRooms != 1 {
		t.Fatalf("MarkSpaceRead = %+v, %v", res, err)
	}
	body := <-bodies
	if body["m.read.private"] != "$evt" || body["m.fully_read"] != "$evt" || body["m.read"] != nil {
		t.Fatalf("private markers = %v", body)
	}
	var typ event.ReceiptType
	if err := svc.sqlDB.QueryRowContext(ctx, `SELECT receipt_type FROM receipt WHERE room_id = ? AND user_id = ?`, roomID, spaceReadSelf).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	if typ != event.ReceiptTypeReadPrivate {
		t.Fatalf("local receipt type = %q, want private", typ)
	}
}
