// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
)

func timelineLoaded(svc *Service, roomID id.RoomID) bool {
	svc.timeline.lock()
	defer svc.timeline.mu.Unlock()
	return svc.timeline.loaded[roomID]
}

func TestTimelineOpenEvictsOldestButPinned(t *testing.T) {
	t.Parallel()
	var tl timeline
	pinned := id.RoomID("!0:example.org")
	for i := range maxLoadedRoomsInMemory {
		if evicted, already := tl.open(id.RoomID(fmt.Sprintf("!%d:example.org", i)), pinned); len(evicted) != 0 || already {
			t.Fatalf("room %d: evicted %v, already %v", i, evicted, already)
		}
	}
	evicted, already := tl.open("!new:example.org", pinned)
	if already || !slices.Equal(evicted, []id.RoomID{"!1:example.org"}) {
		t.Fatalf("evicted %v, already %v; want the oldest room that is not pinned", evicted, already)
	}
	tl.unload(evicted...)
	if _, already = tl.open(evicted[0], pinned); already {
		t.Error("an unloaded room still counts as loaded")
	}
	if _, already = tl.open(pinned, pinned); !already {
		t.Error("the pinned room has to load again")
	}
}

func TestSyncUnloadsResetAndLeftRooms(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	const kept, reset, left, forgotten = id.RoomID("!kept:x"), id.RoomID("!reset:x"), id.RoomID("!left:x"), id.RoomID("!forgotten:x")
	svc.store.WithLock(func(st *state.Store) {
		for i, rid := range []id.RoomID{kept, reset, left, forgotten} {
			st.Rooms[rid] = &state.Room{ID: rid}
			cacheTestEvent(svc, database.EventRowID(i+1), &database.Event{RowID: database.EventRowID(i + 1), RoomID: rid, ID: id.EventID("$" + rid)})
			svc.timeline.open(rid, "")
			svc.timeline.claimReceipt(receiptKey{room: rid}, "$read")
		}
	})
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms:         map[id.RoomID]*jsoncmd.SyncRoom{kept: {}, reset: {Reset: true}},
		ArchivedRooms: []*database.Room{{ID: left, Leave: &database.LeaveInfo{Membership: event.MembershipLeave}}},
		LeftRooms:     []id.RoomID{left, forgotten},
	})
	for _, tc := range []struct {
		room           id.RoomID
		loaded, cached bool
	}{{kept, true, true}, {reset, false, true}, {left, false, true}, {forgotten, false, false}} {
		if got := timelineLoaded(svc, tc.room); got != tc.loaded {
			t.Errorf("%s loaded = %v, want %v", tc.room, got, tc.loaded)
		}
		if got := svc.timeline.eventByID(id.EventID("$"+tc.room)) != nil; got != tc.cached {
			t.Errorf("%s event cached = %v, want %v", tc.room, got, tc.cached)
		}
		// A room whose events stay keeps its receipts, so none is sent twice.
		if resend := svc.timeline.claimReceipt(receiptKey{room: tc.room}, "$read"); resend == tc.cached {
			t.Errorf("%s sends its receipt again = %v, want %v", tc.room, resend, !tc.cached)
		}
	}
}

func TestClearHistoryUnloadsRooms(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx, db := t.Context(), svc.client.DB
	rooms := []id.RoomID{"!a:x", "!b:x"}
	for _, rid := range rooms {
		if err := db.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
		ev := &database.Event{
			RoomID: rid, ID: id.EventID("$" + rid), Sender: inviteSelf, Type: event.EventMessage.Type,
			Timestamp: jsontime.UnixMilliNow(), Content: jsontext.Value(`{"msgtype":"m.text","body":"hi"}`), Unsigned: jsontext.Value("{}"),
		}
		ev.RowID = insertTestRoomEvent(t, svc, ev, true)
		svc.timeline.putEvents([]*database.Event{ev})
		svc.timeline.open(rid, "")
	}
	check := func(rid id.RoomID, want bool) {
		t.Helper()
		if timelineLoaded(svc, rid) != want || (svc.timeline.eventByID(id.EventID("$"+rid)) != nil) != want {
			t.Fatalf("%s loaded and cached, want %v", rid, want)
		}
	}
	if _, err := svc.ClearRoomHistory(ctx, rooms[0]); err != nil {
		t.Fatal(err)
	}
	check(rooms[0], false)
	check(rooms[1], true)
	if _, err := svc.ClearAllHistory(ctx); err != nil {
		t.Fatal(err)
	}
	check(rooms[1], false)
}

// Clearing a room's history must not cut into a page being committed.
func TestClearRoomHistoryWaitsForPaginationTurn(t *testing.T) {
	t.Parallel()
	svc := newCachedRoomService(t, &unrenderedTailHomeserver{})
	release, err := svc.timeline.acquireTurn(t.Context(), paginateRoom, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := svc.ClearRoomHistory(ctx, paginateRoom)
		done <- err
	}()
	waitPaginationQueue(t, svc, 2)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled while the page is loading", err)
	}
	if ev, err := svc.client.DB.Event.GetByID(t.Context(), paginateRoom, paginateNewest); err != nil || ev == nil {
		t.Fatalf("history cleared during another turn: %v, %v", ev, err)
	}
	release()
	if _, err := svc.ClearRoomHistory(t.Context(), paginateRoom); err != nil {
		t.Fatal(err)
	}
	if ev, _ := svc.client.DB.Event.GetByID(t.Context(), paginateRoom, paginateNewest); ev != nil {
		t.Fatal("history kept")
	}
	waitPaginationQueue(t, svc, 0)
}

// The caches are cleared while pages are still loading, whose owners give
// their turns back afterwards.
func TestClearMemoryCachesKeepsPaginationTurns(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	release, err := svc.timeline.acquireTurn(t.Context(), paginateRoom, true)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.timeline.claimOlder(paginateRoom) || !svc.timeline.claimFocused(paginateRoom, true) {
		t.Fatal("room already paginating")
	}
	svc.timeline.claimReplies([]id.EventID{"$reply"})
	svc.clearMemoryCaches()
	if !svc.timeline.claimOlder(paginateRoom) || svc.timeline.claimFocused(paginateRoom, true) {
		t.Error("clearing ends PaginateOlder's claim and keeps the focused timeline's")
	}
	if got := svc.timeline.claimReplies([]id.EventID{"$reply"}); len(got) != 1 {
		t.Error("clearing keeps a reply fetch claimed")
	}
	next := make(chan error, 1)
	go func() {
		done, err := svc.timeline.acquireTurn(t.Context(), paginateRoom, true)
		if err == nil {
			done()
		}
		next <- err
	}()
	waitPaginationQueue(t, svc, 2)
	release()
	select {
	case err := <-next:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the next request never got its turn")
	}
}

func TestTimelineClaimsRepliesOnce(t *testing.T) {
	t.Parallel()
	var tl timeline
	if got := tl.claimReplies([]id.EventID{"", "$a", "$b", "$a"}); !slices.Equal(got, []id.EventID{"$a", "$b"}) {
		t.Fatalf("claimed %v", got)
	}
	tl.missReply("$a")
	tl.finishReply("$b", &database.Event{RowID: 1, ID: "$b"})
	if got := tl.claimReplies([]id.EventID{"$a", "$b"}); !slices.Equal(got, []id.EventID{"$b"}) {
		t.Fatalf("claimed %v; want only the reply that is not known to be missing", got)
	}
	if tl.eventByID("$b") == nil {
		t.Error("found reply not cached")
	}
	for i := range maxReplyMisses {
		tl.missReply(id.EventID(fmt.Sprintf("$miss%d", i)))
	}
	if got := tl.claimReplies([]id.EventID{"$a"}); len(got) != 1 {
		t.Error("missing replies are kept without bound")
	}
}

func TestTimelineReceiptsSentOnce(t *testing.T) {
	t.Parallel()
	var tl timeline
	key := receiptKey{room: "!a:x", typ: event.ReceiptTypeRead}
	if !tl.claimReceipt(key, "$1") || tl.claimReceipt(key, "$1") {
		t.Fatal("receipt sent twice")
	}
	if !tl.claimReceipt(key, "$2") {
		t.Fatal("newer receipt not sent")
	}
	tl.dropReceipt(key, "$1")
	if tl.claimReceipt(key, "$2") {
		t.Error("a late failure dropped the newer receipt")
	}
	tl.dropReceipt(key, "$2")
	if !tl.claimReceipt(key, "$2") {
		t.Error("failed receipt not sent again")
	}
}
