// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	paginateRoom      = id.RoomID("!p:example.org")
	paginateNewest    = id.EventID("$newest")
	paginateMiddle    = id.EventID("$middle")
	paginateOldest    = id.EventID("$oldest")
	paginateFirstPage = "t1"
	paginateLastPage  = "t2"
)

// unrenderedTailHomeserver serves /messages as two pages. The first page holds
// a message followed by an older reaction, so its oldest event is one the
// timeline never renders. The second page holds the first message of the room.
type unrenderedTailHomeserver struct {
	// reactionOnly drops the message from the first page.
	reactionOnly bool
	beforePage   func()

	mu    sync.Mutex
	froms []string
}

func (f *unrenderedTailHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/messages") {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
		return
	}
	if f.beforePage != nil {
		f.beforePage()
	}
	from := r.URL.Query().Get("from")
	f.mu.Lock()
	f.froms = append(f.froms, from)
	f.mu.Unlock()

	base := time.UnixMilli(1700000000000)
	message := func(eventID id.EventID, age time.Duration) map[string]any {
		return map[string]any{
			"type":             "m.room.message",
			"event_id":         eventID,
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(-age).UnixMilli(),
			"content":          map[string]any{"msgtype": "m.text", "body": string(eventID)},
		}
	}
	var chunk []map[string]any
	end := ""
	switch from {
	case paginateFirstPage:
		chunk = []map[string]any{{
			"type":             "m.reaction",
			"event_id":         "$reaction",
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(-2 * time.Minute).UnixMilli(),
			"content": map[string]any{"m.relates_to": map[string]any{
				"rel_type": "m.annotation", "event_id": paginateNewest, "key": "+1",
			}},
		}}
		if !f.reactionOnly {
			chunk = append([]map[string]any{message(paginateMiddle, time.Minute)}, chunk...)
		}
		end = paginateLastPage
	case paginateLastPage:
		chunk = []map[string]any{message(paginateOldest, time.Hour)}
	}
	_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"start": from, "end": end, "chunk": chunk})
}

func (f *unrenderedTailHomeserver) seenFroms() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.froms...)
}

// newUnrenderedTailService opens a room whose local timeline holds one message
// and whose server history continues at paginateFirstPage, and loads that
// message the way EnsureRoomLoaded does.
func newUnrenderedTailService(t *testing.T, hs *unrenderedTailHomeserver) *Service {
	t.Helper()
	svc := newCachedRoomService(t, hs)
	ctx := context.Background()
	resp, err := svc.client.Paginate(ctx, paginateRoom, database.TimelinePos{}, 50, false)
	if err != nil {
		t.Fatalf("initial paginate: %v", err)
	}
	svc.ingestPagination(paginateRoom, resp)
	if !timelineHas(svc, paginateNewest) {
		t.Fatal("newest message not loaded")
	}
	return svc
}

func timelineHas(svc *Service, eventID id.EventID) bool {
	var found bool
	svc.store.WithRLock(func(st *state.Store) {
		found = st.MessageIndexLocked(paginateRoom, eventID) >= 0
	})
	return found
}

func waitPaginationQueue(t *testing.T, svc *Service, n int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		svc.timeline.mu.Lock()
		got := len(svc.timeline.turns[paginateRoom])
		svc.timeline.mu.Unlock()
		if got == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("pagination queue did not reach %d", n)
}

func TestPaginationSharesHistorySearchPage(t *testing.T) {
	t.Parallel()
	for _, anchor := range []bool{false, true} {
		t.Run(map[bool]string{false: "scroll", true: "anchor"}[anchor], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			resume := make(chan struct{})
			started := make(chan struct{})
			hs := &unrenderedTailHomeserver{beforePage: sync.OnceFunc(func() {
				close(started)
				select {
				case <-resume:
				case <-ctx.Done():
				}
			})}
			svc := newUnrenderedTailService(t, hs)
			var wg sync.WaitGroup
			wg.Go(func() { svc.searchHistory(ctx, paginateRoom) })
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			wg.Go(func() {
				if anchor {
					if !svc.LoadMessageContext(ctx, paginateRoom, paginateMiddle) {
						t.Error("anchor not loaded")
					}
				} else if err := svc.PaginateOlder(ctx, paginateRoom); err != nil {
					t.Error(err)
				}
			})
			waitPaginationQueue(t, svc, 2)
			close(resume)
			wg.Wait()
			if !timelineHas(svc, paginateMiddle) || len(hs.seenFroms()) != 1 {
				t.Fatalf("expected cached middle message, requests: %v", hs.seenFroms())
			}
		})
	}
}

func TestRoomPaginationPriorityAndCancellation(t *testing.T) {
	t.Parallel()
	svc := newUnrenderedTailService(t, &unrenderedTailHomeserver{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	release, err := svc.timeline.acquireTurn(ctx, paginateRoom, false)
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan bool, 2)
	enqueue := func(ctx context.Context, foreground bool) {
		done, err := svc.timeline.acquireTurn(ctx, paginateRoom, foreground)
		if err == nil {
			order <- foreground
			done()
		}
	}
	go enqueue(ctx, false)
	waitPaginationQueue(t, svc, 2)
	child, stop := context.WithCancel(ctx)
	go enqueue(child, true)
	waitPaginationQueue(t, svc, 3)
	stop()
	waitPaginationQueue(t, svc, 2)
	go enqueue(ctx, true)
	waitPaginationQueue(t, svc, 3)
	release()
	for _, want := range []bool{true, false} {
		select {
		case got := <-order:
			if got != want {
				t.Fatalf("foreground=%v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	waitPaginationQueue(t, svc, 0)
}

// Each history request must continue below every event already fetched, not
// below the oldest rendered message.
func TestPaginateOlderPassesUnrenderedTail(t *testing.T) {
	t.Parallel()
	hs := &unrenderedTailHomeserver{}
	svc := newUnrenderedTailService(t, hs)

	for range 3 {
		if err := svc.PaginateOlder(context.Background(), paginateRoom); err != nil {
			t.Fatalf("PaginateOlder: %v", err)
		}
	}
	if !timelineHas(svc, paginateMiddle) || !timelineHas(svc, paginateOldest) {
		t.Fatalf("history not fully loaded after 3 PaginateOlder calls; /messages from tokens: %q, want %q", hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

// The chat list asks for older history once per new earliest row, so a single
// call must keep going until an older message is rendered.
func TestPaginateOlderContinuesPastUnrenderedPage(t *testing.T) {
	t.Parallel()
	hs := &unrenderedTailHomeserver{reactionOnly: true}
	svc := newUnrenderedTailService(t, hs)

	if err := svc.PaginateOlder(context.Background(), paginateRoom); err != nil {
		t.Fatalf("PaginateOlder: %v", err)
	}
	if !timelineHas(svc, paginateOldest) {
		t.Fatalf("oldest message not loaded after one PaginateOlder call; /messages from tokens: %q, want %q", hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

func TestLoadMessageContextPassesUnrenderedTail(t *testing.T) {
	t.Parallel()
	hs := &unrenderedTailHomeserver{}
	svc := newUnrenderedTailService(t, hs)

	if !svc.LoadMessageContext(context.Background(), paginateRoom, paginateOldest) {
		t.Fatalf("LoadMessageContext did not reach %s; /messages from tokens: %q, want %q", paginateOldest, hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

// Even after server history is complete (PrevBatch == "end"), local DB events
// above the loaded in-memory window must still paginate, and room metadata
// refreshes from sync must not overwrite HistoryStart or LoadingOlder.
func TestPaginateOlderReadsLocalDBWhenPrevBatchComplete(t *testing.T) {
	t.Parallel()
	hs := &unrenderedTailHomeserver{}
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := db.Timeline.SetLeadingGap(ctx, paginateRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatalf("clear leading gap: %v", err)
	}
	base := time.UnixMilli(1700000000000)
	oldRow, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateOldest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(base.Add(-time.Hour)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"oldest"}`),
		Unsigned:  jsontext.Value(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store oldest event: %v", err)
	}
	newRow, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateNewest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(base),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"newest"}`),
		Unsigned:  jsontext.Value(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store newest event: %v", err)
	}
	tuples, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{oldRow, newRow})
	if err != nil {
		t.Fatalf("append timeline: %v", err)
	}

	dbRoom, err := db.Room.Get(ctx, paginateRoom)
	if err != nil || dbRoom == nil {
		t.Fatalf("get db room: %v", err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		// Simulate initial sync delivering room meta (PrevBatch="end") and only the newest event.
		r := svc.convertRoom(dbRoom, nil)
		if r.HistoryStart != state.HistoryUnknown {
			t.Fatalf("convertRoom HistoryStart = %v, want HistoryUnknown", r.HistoryStart)
		}
		r.LoadingOlder = true
		// Subsequent sync refresh must preserve HistoryStart and LoadingOlder.
		r = svc.convertRoom(dbRoom, r)
		if r.HistoryStart != state.HistoryUnknown || !r.LoadingOlder {
			t.Fatalf("convertRoom lost pagination state: HistoryStart=%v LoadingOlder=%v", r.HistoryStart, r.LoadingOlder)
		}
		r.LoadingOlder = false
		st.Rooms[paginateRoom] = r
		st.UpsertMessageLocked(paginateRoom, &state.Message{
			EventID:     paginateNewest,
			RoomID:      paginateRoom,
			TimelinePos: state.TimelinePos{Rank: tuples[1].Timeline.Rank, Seq: tuples[1].Timeline.Seq},
			Timestamp:   base,
			Body:        "newest",
		})
	})

	if err := svc.PaginateOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("first PaginateOlder: %v", err)
	}
	if !timelineHas(svc, paginateOldest) {
		t.Fatalf("expected %s to load from local DB despite PrevBatch=end", paginateOldest)
	}
	if err := svc.PaginateOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("second PaginateOlder: %v", err)
	}
	var hsState state.HistoryStart
	svc.store.WithRLock(func(st *state.Store) {
		hsState = st.Rooms[paginateRoom].HistoryStart
	})
	if hsState != state.HistoryReached {
		t.Fatalf("HistoryStart after exhausting local DB = %v, want HistoryReached", hsState)
	}
	if froms := hs.seenFroms(); len(froms) != 0 {
		t.Fatalf("expected 0 /messages requests when PrevBatch=end, got %q", froms)
	}
}

func TestTrimTimelineHeadResetsHistoryStart(t *testing.T) {
	t.Parallel()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[paginateRoom] = &state.Room{
			ID:           paginateRoom,
			HistoryStart: state.HistoryReached,
		}
		for i := 0; i < 5; i++ {
			s.Timelines[paginateRoom] = append(s.Timelines[paginateRoom], &state.Message{
				EventID: id.EventID("$m" + string(rune('0'+i))),
				RoomID:  paginateRoom,
			})
		}
		trimTimelineHeadLocked(s, paginateRoom, 3)
		if got := len(s.Timelines[paginateRoom]); got != 3 {
			t.Fatalf("trimmed len = %d, want 3", got)
		}
		if got := s.Rooms[paginateRoom].HistoryStart; got != state.HistoryMore {
			t.Fatalf("HistoryStart after trim = %v, want HistoryMore", got)
		}
	})
}

func newCachedRoomService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := db.Timeline.SetLeadingGap(ctx, paginateRoom, paginateFirstPage); err != nil {
		t.Fatalf("set leading gap: %v", err)
	}
	rowID, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateNewest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(1700000000000)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"newest"}`),
		Unsigned:  jsontext.Value(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store newest event: %v", err)
	}
	if _, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{rowID}); err != nil {
		t.Fatalf("append newest event: %v", err)
	}

	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom}
	})
	return svc
}
func TestRoomEntryPublishesPinsAndCachedTimelineTogether(t *testing.T) {
	t.Parallel()
	svc := newCachedRoomService(t, &unrenderedTailHomeserver{})
	ctx := context.Background()
	db := svc.client.DB
	r, err := db.Room.Get(ctx, paginateRoom)
	if err != nil {
		t.Fatal(err)
	}
	r.HasMemberList = true
	if err = db.Room.Update(ctx, r); err != nil {
		t.Fatal(err)
	}
	key := ""
	row, err := db.Event.Upsert(ctx, &database.Event{RoomID: paginateRoom, ID: "$pin", Sender: inviteSelf, Type: event.StatePinnedEvents.Type, StateKey: &key, Timestamp: jsontime.UM(time.Now()), Content: jsontext.Value(`{"pinned":["$newest"]}`), Unsigned: jsontext.Value("{}"), Reactions: map[string]int{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CurrentState.Set(ctx, paginateRoom, event.StatePinnedEvents, "", row, ""); err != nil {
		t.Fatal(err)
	}
	updates := 0
	svc.onChange = func() {
		updates++
		svc.store.WithRLock(func(st *state.Store) {
			if len(st.PinnedMessages[paginateRoom]) != 1 || st.MessageIndexLocked(paginateRoom, paginateNewest) < 0 || st.MembersRev[paginateRoom] == 0 {
				t.Error("partial room snapshot")
			}
		})
	}
	svc.EnsureRoomLoaded(ctx, paginateRoom)
	if updates != 1 {
		t.Fatalf("got %d updates, want one", updates)
	}
}

func TestReloadTimelineReplacesScrambledTimeline(t *testing.T) {
	t.Parallel()
	base := time.UnixMilli(1700000000000)
	var seenFrom []string
	hs := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/messages") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
			return
		}
		seenFrom = append(seenFrom, r.URL.Query().Get("from"))
		// /messages returns newest first (dir=b) in clean topological order.
		chunk := []map[string]any{
			{
				"type": "m.room.message", "event_id": "$clean3", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.Add(2 * time.Hour).UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "third"},
			},
			{
				"type": "m.room.message", "event_id": "$clean2", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.Add(time.Hour).UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "second"},
			},
			{
				"type": "m.room.message", "event_id": "$clean1", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "first"},
			},
		}
		_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"start": "", "end": "t-clean", "chunk": chunk})
	})

	svc := newCachedRoomService(t, hs)
	ctx := context.Background()
	// Seed store with a scrambled timeline first.
	svc.store.WithLock(func(st *state.Store) {
		st.Timelines[paginateRoom] = []*state.Message{
			{EventID: "$old1", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Seq: 1}, Timestamp: base.Add(10 * time.Hour)},
			{EventID: "$old2", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Seq: 2}, Timestamp: base.Add(1 * time.Hour)},
			{EventID: "$old3", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Seq: 3}, Timestamp: base.Add(12 * time.Hour)},
			{EventID: "$old4", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Seq: 4}, Timestamp: base.Add(2 * time.Hour)},
		}
		st.TimelineRev[paginateRoom] = 1
	})

	if err := svc.ReloadTimeline(ctx, paginateRoom); err != nil {
		t.Fatalf("ReloadTimeline: %v", err)
	}
	if len(seenFrom) != 1 || seenFrom[0] != "" {
		t.Fatalf("/messages from tokens = %q, want single empty from", seenFrom)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msgs := st.Timelines[paginateRoom]
		if len(msgs) != 3 {
			t.Fatalf("got %d messages, want 3", len(msgs))
		}
		want := []id.EventID{"$clean1", "$clean2", "$clean3"}
		for i, w := range want {
			if msgs[i].EventID != w {
				t.Fatalf("msg[%d] = %s, want %s", i, msgs[i].EventID, w)
			}
		}
		if state.HasOutOfOrderTimeline(msgs) {
			t.Fatal("reloaded timeline still detected as out of order")
		}
	})
}

func TestActiveRoomGapAutoBridgePreservesTimelineWithoutReset(t *testing.T) {
	t.Parallel()
	base := time.UnixMilli(1700000000000)
	var froms []string
	var mu sync.Mutex
	hs := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			http.NotFound(w, r)
			return
		}
		from := r.URL.Query().Get("from")
		mu.Lock()
		froms = append(froms, from)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		chunk := []map[string]any{
			{
				"type": "m.room.message", "event_id": "$m4", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.Add(4 * time.Second).UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "m4"},
			},
			{
				"type": "m.room.message", "event_id": "$m3", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.Add(3 * time.Second).UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "m3"},
			},
			{
				"type": "m.room.message", "event_id": "$m2", "room_id": paginateRoom,
				"sender": "@bob:example.org", "origin_server_ts": base.Add(2 * time.Second).UnixMilli(),
				"content": map[string]any{"msgtype": "m.text", "body": "m2"},
			},
		}
		_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"start": from, "end": "older_tok", "chunk": chunk})
	})

	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatal(err)
	}
	upsert := func(eid id.EventID, sec int) (*database.Event, database.EventRowID) {
		ev := &database.Event{
			RoomID:    paginateRoom,
			ID:        eid,
			Sender:    "@bob:example.org",
			Type:      "m.room.message",
			Timestamp: jsontime.UM(base.Add(time.Duration(sec) * time.Second)),
			Content:   jsontext.Value(fmt.Sprintf(`{"msgtype":"m.text","body":%q}`, string(eid))),
			Unsigned:  jsontext.Value("{}"),
		}
		rowID, err := db.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		ev.RowID = rowID
		return ev, rowID
	}

	_, r1 := upsert("$m1", 1)
	_, r2 := upsert("$m2", 2)
	oldTuples, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{r1, r2})
	if err != nil {
		t.Fatal(err)
	}

	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom, HistoryStart: state.HistoryReached}
		st.Timelines[paginateRoom] = []*state.Message{
			{EventID: "$m1", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Rank: oldTuples[0].Timeline.Rank, Seq: oldTuples[0].Timeline.Seq}, Timestamp: base.Add(time.Second), Body: "$m1"},
			{EventID: "$m2", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Rank: oldTuples[1].Timeline.Rank, Seq: oldTuples[1].Timeline.Seq}, Timestamp: base.Add(2 * time.Second), Body: "$m2"},
		}
	})
	svc.SetActiveRoom(paginateRoom)

	// Simulate hicli persisting a true gap ($m5, $m6) and emitting SyncComplete with Reset=true.
	ev5, r5 := upsert("$m5", 5)
	ev6, r6 := upsert("$m6", 6)
	newTuples, err := db.Timeline.AppendWithGap(ctx, paginateRoom, "gap_tok", []database.EventRowID{r5, r6})
	if err != nil {
		t.Fatal(err)
	}
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			paginateRoom: {
				Reset:    true,
				Timeline: newTuples,
				Events:   []*database.Event{ev5, ev6},
			},
		},
	})

	mu.Lock()
	gotFroms := append([]string(nil), froms...)
	mu.Unlock()
	if !slices.Equal(gotFroms, []string{"gap_tok"}) {
		t.Fatalf("/messages froms = %v, want [gap_tok]", gotFroms)
	}

	svc.store.WithRLock(func(st *state.Store) {
		msgs := st.Timelines[paginateRoom]
		gotIDs := make([]id.EventID, len(msgs))
		for i, m := range msgs {
			gotIDs[i] = m.EventID
		}
		want := []id.EventID{"$m1", "$m2", "$m3", "$m4", "$m5", "$m6"}
		if !slices.Equal(gotIDs, want) {
			t.Fatalf("active timeline after auto-bridge = %v, want %v", gotIDs, want)
		}
		if st.Rooms[paginateRoom].HistoryStart != state.HistoryReached {
			t.Fatalf("HistoryStart = %v, want preserved HistoryReached", st.Rooms[paginateRoom].HistoryStart)
		}
	})
}

func TestActiveRoomGapOverBudgetFallsBackToResetAndPreservesDisk(t *testing.T) {
	t.Parallel()
	base := time.UnixMilli(1700000000000)
	hs := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("from") {
		case "gap_p1":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": "gap_p1", "end": "gap_p2",
				"chunk": []map[string]any{{
					"type": "m.room.message", "event_id": "$m7", "room_id": paginateRoom,
					"sender": "@bob:example.org", "origin_server_ts": base.Add(7 * time.Second).UnixMilli(),
					"content": map[string]any{"msgtype": "m.text", "body": "m7"},
				}},
			})
		case "gap_p2":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": "gap_p2", "end": "gap_p3",
				"chunk": []map[string]any{{
					"type": "m.room.message", "event_id": "$m6", "room_id": paginateRoom,
					"sender": "@bob:example.org", "origin_server_ts": base.Add(6 * time.Second).UnixMilli(),
					"content": map[string]any{"msgtype": "m.text", "body": "m6"},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	})

	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatal(err)
	}
	upsert := func(eid id.EventID, sec int) (*database.Event, database.EventRowID) {
		ev := &database.Event{
			RoomID:    paginateRoom,
			ID:        eid,
			Sender:    "@bob:example.org",
			Type:      "m.room.message",
			Timestamp: jsontime.UM(base.Add(time.Duration(sec) * time.Second)),
			Content:   jsontext.Value(fmt.Sprintf(`{"msgtype":"m.text","body":%q}`, string(eid))),
			Unsigned:  jsontext.Value("{}"),
		}
		rowID, err := db.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		ev.RowID = rowID
		return ev, rowID
	}

	_, r1 := upsert("$m1", 1)
	oldTuples, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{r1})
	if err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom, HistoryStart: state.HistoryReached}
		st.Timelines[paginateRoom] = []*state.Message{
			{EventID: "$m1", RoomID: paginateRoom, TimelinePos: state.TimelinePos{Rank: oldTuples[0].Timeline.Rank, Seq: oldTuples[0].Timeline.Seq}, Timestamp: base.Add(time.Second), Body: "$m1"},
		}
	})
	svc.SetActiveRoom(paginateRoom)

	ev8, r8 := upsert("$m8", 8)
	newTuples, err := db.Timeline.AppendWithGap(ctx, paginateRoom, "gap_p1", []database.EventRowID{r8})
	if err != nil {
		t.Fatal(err)
	}
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			paginateRoom: {
				Reset:    true,
				Timeline: newTuples,
				Events:   []*database.Event{ev8},
			},
		},
	})

	svc.store.WithRLock(func(st *state.Store) {
		msgs := st.Timelines[paginateRoom]
		if len(msgs) != 1 || msgs[0].EventID != "$m8" {
			t.Fatalf("timeline after over-budget fallback = %+v, want [$m8]", msgs)
		}
		if st.Rooms[paginateRoom].HistoryStart != state.HistoryUnknown {
			t.Fatalf("HistoryStart = %v, want HistoryUnknown after fallback reset", st.Rooms[paginateRoom].HistoryStart)
		}
	})
	// Older chunk ($m1) is still preserved on disk.
	hasOld, err := db.Timeline.Has(ctx, paginateRoom, r1)
	if err != nil || !hasOld {
		t.Fatalf("old event $m1 lost from disk: has=%v err=%v", hasOld, err)
	}
}

func TestTimelineRebalancedRefreshesInMemoryPositions(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	base := time.UnixMilli(1700000000000)

	origMsg := &state.Message{
		EventID:     "$m1",
		RoomID:      paginateRoom,
		TimelinePos: state.TimelinePos{Rank: 5, Seq: 1},
		Timestamp:   base,
		Body:        "m1",
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom}
		st.Timelines[paginateRoom] = []*state.Message{origMsg}
	})
	svc.timeline.putEvents([]*database.Event{{
		RowID:       42,
		RoomID:      paginateRoom,
		ID:          "$m1",
		TimelinePos: database.TimelinePos{Rank: 5, Seq: 1},
	}})

	svc.handleEvent(&jsoncmd.TimelineRebalanced{
		RoomID:  paginateRoom,
		RankMap: map[int64]int64{5: 1048576},
	})

	// Existing snapshot pointer must remain immutable while store holds the updated rank.
	if origMsg.TimelinePos.Rank != 5 {
		t.Fatalf("original snapshot mutated in place: %+v", origMsg.TimelinePos)
	}
	svc.store.WithRLock(func(st *state.Store) {
		got := st.Timelines[paginateRoom][0].TimelinePos
		if want := (state.TimelinePos{Rank: 1048576, Seq: 1}); got != want {
			t.Fatalf("store TimelinePos = %+v, want %+v", got, want)
		}
	})
	cached := svc.timeline.event(42)
	if cached == nil || cached.TimelinePos.Rank != 1048576 {
		t.Fatalf("cached event pos = %+v, want rank 1048576", cached)
	}
}
