// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

// timelineJSON is a joined room sync whose timeline has text events with the
// given numbers as event IDs and timestamps.
func timelineJSON(limited bool, prevBatch string, nums ...int) string {
	evts := make([]string, len(nums))
	for i, n := range nums {
		evts[i] = `{"type":"m.room.message","event_id":"$` + strconv.Itoa(n) + `","origin_server_ts":` + strconv.Itoa(n) +
			`,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}`
	}
	return `{"timeline":{"limited":` + strconv.FormatBool(limited) + `,"prev_batch":"` + prevBatch +
		`","events":[` + strings.Join(evts, ",") + `]}}`
}

func eventIDs(nums ...int) []id.EventID {
	ids := make([]id.EventID, len(nums))
	for i, n := range nums {
		ids[i] = id.EventID("$" + strconv.Itoa(n))
	}
	return ids
}

// storedTimeline returns the stored timeline of sendTestRoom, oldest first.
func storedTimeline(t *testing.T, h *HiClient, ctx context.Context) []id.EventID {
	t.Helper()
	evts, err := h.DB.Timeline.Get(ctx, sendTestRoom, 100, database.TimelinePos{})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]id.EventID, len(evts))
	for i, evt := range evts {
		ids[len(evts)-1-i] = evt.ID
	}
	return ids
}

// A limited batch replaces the stored timeline only when it shares no event
// with it, or when it reaches further back than the stored timeline so
// replacing adds history without losing any. Otherwise the stored timeline and
// its prev_batch stay, and only newer events are appended.
func TestLimitedSyncKeepsStoredHistory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		stored    []int
		batch     []int
		want      []int
		appended  int
		reset     bool
		prevBatch string
	}{
		{"continues the stored timeline", []int{1, 2, 3, 4}, []int{3, 4, 5, 6}, []int{1, 2, 3, 4, 5, 6}, 2, false, "p1"},
		{"nothing new", []int{1, 2, 3, 4}, []int{3, 4}, []int{1, 2, 3, 4}, 0, false, "p1"},
		{"starts at oldest stored event", []int{1, 2}, []int{1, 2, 3}, []int{1, 2, 3}, 1, false, "p1"},
		{"gap", []int{1, 2}, []int{5, 6}, []int{5, 6}, 2, true, "p2"},
		{"reaches further back than stored", []int{3, 4}, []int{1, 2, 3, 4, 5}, []int{1, 2, 3, 4, 5}, 5, true, "p2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx, sc := leftClient(t)
			syncJoined(t, h, ctx, timelineJSON(false, "p1", tc.stored...))
			delete(sc.Rooms, sendTestRoom)
			syncJoined(t, h, ctx, timelineJSON(true, "p2", tc.batch...))
			if got, want := storedTimeline(t, h, ctx), eventIDs(tc.want...); !slices.Equal(got, want) {
				t.Errorf("stored timeline = %v, want %v", got, want)
			}
			sr := sc.Rooms[sendTestRoom]
			if sr == nil {
				if tc.reset || tc.appended != 0 {
					t.Fatalf("missing sync payload, want reset=%v appended=%d", tc.reset, tc.appended)
				}
			} else if sr.Reset != tc.reset || len(sr.Timeline) != tc.appended {
				t.Errorf("sync payload reset = %v with %d appended, want %v with %d", sr.Reset, len(sr.Timeline), tc.reset, tc.appended)
			}
			gap, err := h.DB.Timeline.GetGapBefore(ctx, sendTestRoom, database.TimelinePos{})
			if err != nil {
				t.Fatal(err)
			}
			gotPrevBatch := ""
			if gap != nil {
				gotPrevBatch = gap.PrevBatch
			}
			if gotPrevBatch != tc.prevBatch {
				t.Errorf("newest gap prev_batch = %q, want %q", gotPrevBatch, tc.prevBatch)
			}
		})
	}
}

func TestLimitedSyncOverlapDoesNotDoubleCountUnreads(t *testing.T) {
	h, ctx, sc := leftClient(t)
	h.firstSyncReceived = true
	syncJoined(t, h, ctx, timelineJSON(false, "p1", 1, 2, 3, 4))
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	if room.UnreadMessages != 4 {
		t.Fatalf("initial unread messages = %d, want 4", room.UnreadMessages)
	}

	delete(sc.Rooms, sendTestRoom)
	syncJoined(t, h, ctx, timelineJSON(true, "p2", 3, 4, 5, 6))
	room, err = h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	if room.UnreadMessages != 6 {
		t.Fatalf("unread messages after overlap = %d, want 6", room.UnreadMessages)
	}

	// A new own read receipt on an already-stored overlapping event must
	// still recalculate unreads when new messages arrive in the same batch.
	syncJoined(t, h, ctx, `{
		"ephemeral":{"events":[{"type":"m.receipt","content":{"$4":{"m.read":{"@test:example.org":{"ts":10}}}}}]},
		"timeline":{"limited":true,"prev_batch":"p3","events":[
			{"type":"m.room.message","event_id":"$5","origin_server_ts":5,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","event_id":"$6","origin_server_ts":6,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","event_id":"$7","origin_server_ts":7,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
		]}
	}`)
	room, err = h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	if room.UnreadMessages != 3 {
		t.Fatalf("unread messages after receipt on $4 = %d, want 3", room.UnreadMessages)
	}
}

func TestLimitedSyncOverlapPreservesLegacyV3State(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{"timeline":{"prev_batch":"p1","events":[
		{"type":"m.room.message","event_id":"$1","origin_server_ts":1,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
		{"type":"m.room.name","state_key":"","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"name":"After"}},
		{"type":"m.room.message","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
	]}}`)
	// Legacy /v3/sync (without state_after) puts the pre-timeline state in
	// state.Events and the newer state change in the overlapping prefix.
	syncJoined(t, h, ctx, `{
		"state":{"events":[{"type":"m.room.name","state_key":"","event_id":"$0","origin_server_ts":0,"sender":"@m:x","content":{"name":"Before"}}]},
		"timeline":{"limited":true,"prev_batch":"p2","events":[
			{"type":"m.room.name","state_key":"","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"name":"After"}},
			{"type":"m.room.message","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","event_id":"$4","origin_server_ts":4,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
		]}
	}`)
	if got := currentStateID(t, h, ctx, event.StateRoomName, ""); got != "$2" {
		t.Fatalf("current room name event = %q, want $2", got)
	}
	if got := roomName(t, h, ctx); got != "After" {
		t.Fatalf("room name = %q, want After", got)
	}
	if got, want := storedTimeline(t, h, ctx), eventIDs(1, 2, 3, 4); !slices.Equal(got, want) {
		t.Fatalf("stored timeline = %v, want %v", got, want)
	}
}

func TestLimitedSyncOverlapRedactsStoredEvent(t *testing.T) {
	h, ctx, sc := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p1", 1, 2, 3))
	delete(sc.Rooms, sendTestRoom)
	syncJoined(t, h, ctx, `{"timeline":{"limited":true,"prev_batch":"p2","events":[
		{"type":"m.room.message","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
		{"type":"m.room.message","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
		{"type":"m.room.redaction","event_id":"$4","redacts":"$3","origin_server_ts":4,"sender":"@m:x","content":{"redacts":"$3"}}
	]}}`)
	sr := sc.Rooms[sendTestRoom]
	if sr == nil || sr.Reset {
		t.Fatalf("sync room = %+v, want non-reset payload", sr)
	}
	evt, err := h.DB.Event.GetByID(ctx, sendTestRoom, "$3")
	if err != nil || evt == nil {
		t.Fatalf("get $3: %v %v", evt, err)
	}
	if evt.RedactedBy != "$4" {
		t.Fatalf("$3 redacted_by = %q, want $4", evt.RedactedBy)
	}
	var sawRedacted bool
	for _, e := range sr.Events {
		if e.ID == "$3" && e.RedactedBy == "$4" {
			sawRedacted = true
		}
	}
	if !sawRedacted {
		t.Fatalf("sync payload events did not include redacted $3: %+v", sr.Events)
	}
}

func TestLimitedSyncOverlapKeepsOutboundSession(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipLeave)
	syncJoined(t, h, ctx, timelineJSON(false, "p1", 1, 2))
	syncJoined(t, h, ctx, `{"state_after":{"events":[`+bobMember("$bob1", "leave", "leave")+`]},"timeline":{"limited":true,"prev_batch":"p2","events":[`+`{"type":"m.room.message","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},`+`{"type":"m.room.message","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}`+`]}}`)
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session dropped despite overlapping timeline without a gap")
	}
}

func TestTrueGapPreservesHistoryAndStitchesOnPaginate(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1, 2))
	// Mark start of history reached before the gap arrives.
	if err := h.DB.Timeline.SetLeadingGap(ctx, sendTestRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatal(err)
	}
	// True gap: $5 and $6 arrive with no overlap against [$1, $2].
	syncJoined(t, h, ctx, timelineJSON(true, "p1", 5, 6))

	var froms []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			http.NotFound(w, r)
			return
		}
		froms = append(froms, r.URL.Query().Get("from"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"start":"p1","end":"p_older","chunk":[
			{"type":"m.room.message","room_id":"!room:example.org","event_id":"$4","origin_server_ts":4,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","room_id":"!room:example.org","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","room_id":"!room:example.org","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
		]}`))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	// Page 1 (cached): reads latest contiguous segment [$6, $5].
	p1, err := h.Paginate(ctx, sendTestRoom, database.TimelinePos{}, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Events) != 2 || p1.Events[0].ID != "$6" || p1.Events[1].ID != "$5" {
		t.Fatalf("page 1 = %+v, want [$6 $5]", p1.Events)
	}

	// Page 2 (server): hits gap p1, fetches $4, $3, overlaps $2, and closes the gap.
	p2, err := h.Paginate(ctx, sendTestRoom, p1.Events[1].TimelinePos, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Events) != 2 || p2.Events[0].ID != "$4" || p2.Events[1].ID != "$3" || !p2.HasMore {
		t.Fatalf("page 2 = %+v (hasMore=%v), want [$4 $3] hasMore=true", p2.Events, p2.HasMore)
	}
	if !slices.Equal(froms, []string{"p1"}) {
		t.Fatalf("/messages from = %v, want [p1]", froms)
	}

	// Page 3 (cached): reads preserved older chunk [$2, $1] locally with 0 server calls.
	p3, err := h.Paginate(ctx, sendTestRoom, p2.Events[1].TimelinePos, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if p3.FromServer || len(p3.Events) != 2 || p3.Events[0].ID != "$2" || p3.Events[1].ID != "$1" {
		t.Fatalf("page 3 = %+v (fromServer=%v), want cached [$2 $1]", p3.Events, p3.FromServer)
	}

	// Page 4: no leading gap remains, so pagination completes with 0 server calls.
	p4, err := h.Paginate(ctx, sendTestRoom, p3.Events[1].TimelinePos, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if p4.HasMore || len(p4.Events) != 0 || len(froms) != 1 {
		t.Fatalf("page 4 = %+v (hasMore=%v, froms=%v), want empty complete with 1 total /messages call", p4.Events, p4.HasMore, froms)
	}
}

func TestIncrementalSyncPreservesPaginationComplete(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p1", 1, 2))
	if err := h.DB.Timeline.SetLeadingGap(ctx, sendTestRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatal(err)
	}
	syncJoined(t, h, ctx, timelineJSON(false, "p2_incremental", 3))
	gap, err := h.DB.Timeline.GetGapBefore(ctx, sendTestRoom, database.TimelinePos{})
	if err != nil {
		t.Fatal(err)
	}
	if gap != nil {
		t.Fatalf("incremental sync recreated leading gap: %+v", gap)
	}
	if got, want := storedTimeline(t, h, ctx), eventIDs(1, 2, 3); !slices.Equal(got, want) {
		t.Fatalf("stored timeline = %v, want %v", got, want)
	}
}

func TestBridgeLatestGapClosesAcrossTwoPages(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1, 2))
	oldEvts, err := h.DB.Timeline.Get(ctx, sendTestRoom, 10, database.TimelinePos{})
	if err != nil || len(oldEvts) != 2 {
		t.Fatalf("initial timeline = %v, err=%v", oldEvts, err)
	}
	after := oldEvts[0].TimelinePos // $2

	// True gap: $7 and $8 arrive with missing $3..$6.
	syncJoined(t, h, ctx, timelineJSON(true, "gap_p1", 7, 8))
	newEvts, err := h.DB.Timeline.Get(ctx, sendTestRoom, 10, database.TimelinePos{})
	if err != nil || len(newEvts) != 2 {
		t.Fatalf("tail timeline = %v, err=%v", newEvts, err)
	}
	before := newEvts[1].TimelinePos // $7

	var froms []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			http.NotFound(w, r)
			return
		}
		from := r.URL.Query().Get("from")
		froms = append(froms, from)
		w.Header().Set("Content-Type", "application/json")
		switch from {
		case "gap_p1":
			_, _ = w.Write([]byte(`{"start":"gap_p1","end":"gap_p2","chunk":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$6","origin_server_ts":6,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$5","origin_server_ts":5,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		case "gap_p2":
			_, _ = w.Write([]byte(`{"start":"gap_p2","end":"gap_older","chunk":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$4","origin_server_ts":4,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		default:
			t.Errorf("unexpected /messages from=%q", from)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	resp, _, bridged, err := h.BridgeLatestGap(ctx, sendTestRoom, after, before, 2, 10, 50)
	if err != nil {
		t.Fatalf("BridgeLatestGap: %v", err)
	}
	if !bridged || resp == nil {
		t.Fatalf("bridged = %v, resp = %+v; want bridged=true", bridged, resp)
	}
	if !slices.Equal(froms, []string{"gap_p1", "gap_p2"}) {
		t.Fatalf("/messages froms = %v, want [gap_p1 gap_p2]", froms)
	}
	gotSpan := make([]id.EventID, len(resp.Events))
	for i, e := range resp.Events {
		gotSpan[i] = e.ID
	}
	if !slices.Equal(gotSpan, eventIDs(3, 4, 5, 6)) {
		t.Fatalf("bridged span = %v, want [$3 $4 $5 $6]", gotSpan)
	}
	if got, want := storedTimeline(t, h, ctx), eventIDs(1, 2, 3, 4, 5, 6, 7, 8); !slices.Equal(got, want) {
		t.Fatalf("full stored timeline = %v, want %v", got, want)
	}
}

func TestBridgeLatestGapFallsBackWhenOverBudget(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1, 2))
	oldEvts, err := h.DB.Timeline.Get(ctx, sendTestRoom, 10, database.TimelinePos{})
	if err != nil || len(oldEvts) != 2 {
		t.Fatal(err)
	}
	after := oldEvts[0].TimelinePos

	syncJoined(t, h, ctx, timelineJSON(true, "gap_p1", 9, 10))
	newEvts, err := h.DB.Timeline.Get(ctx, sendTestRoom, 10, database.TimelinePos{})
	if err != nil || len(newEvts) != 2 {
		t.Fatal(err)
	}
	before := newEvts[1].TimelinePos

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("from") {
		case "gap_p1":
			_, _ = w.Write([]byte(`{"start":"gap_p1","end":"gap_p2","chunk":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$8","origin_server_ts":8,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		case "gap_p2":
			_, _ = w.Write([]byte(`{"start":"gap_p2","end":"gap_p3","chunk":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$7","origin_server_ts":7,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	resp, _, bridged, err := h.BridgeLatestGap(ctx, sendTestRoom, after, before, 2, 10, 50)
	if err != nil {
		t.Fatalf("BridgeLatestGap: %v", err)
	}
	if bridged || resp != nil {
		t.Fatalf("expected bridged=false when gap exceeds maxPages, got bridged=%v resp=%+v", bridged, resp)
	}
	// Fetched pages ($7, $8) remain stored on disk ahead of the advanced gap token.
	if got, want := storedTimeline(t, h, ctx), eventIDs(7, 8, 9, 10); !slices.Equal(got, want) {
		t.Fatalf("tail segment after partial bridge = %v, want %v", got, want)
	}
	gap, err := h.DB.Timeline.GetGapBefore(ctx, sendTestRoom, database.TimelinePos{})
	if err != nil || gap == nil || gap.PrevBatch != "gap_p3" {
		t.Fatalf("remaining gap = %+v, err=%v; want gap_p3", gap, err)
	}
}

func TestRebalanceEmitsTimelineRebalancedAndUpdatesRanks(t *testing.T) {
	h, ctx, _ := leftClient(t)
	var rebalanced []*jsoncmd.TimelineRebalanced
	origHandler := h.EventHandler
	h.EventHandler = func(evt any) {
		if rb, ok := evt.(*jsoncmd.TimelineRebalanced); ok {
			rebalanced = append(rebalanced, rb)
		}
		if origHandler != nil {
			origHandler(evt)
		}
	}

	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1))
	syncJoined(t, h, ctx, timelineJSON(true, "p_mid", 10))
	// Insert an empty second gap right after p_mid with adjacent sort_rank (diff=1)
	// so EnsureItemsAfterGap must rebalance sort_rank values before inserting an items chunk.
	gap, err := h.DB.Timeline.GetGapBefore(ctx, sendTestRoom, database.TimelinePos{})
	if err != nil || gap == nil {
		t.Fatalf("GetGapBefore = %+v, err=%v", gap, err)
	}
	if _, err := h.DB.Exec(ctx, `INSERT INTO timeline_chunk (room_id, prev_chunk, next_chunk, kind, prev_batch, sort_rank) VALUES ($1, $2, $3, 1, 'p_inner', $4)`, sendTestRoom, gap.ID, gap.NextChunk, gap.SortRank+1); err != nil {
		t.Fatal(err)
	}
	var innerID int64
	if err := h.DB.QueryRow(ctx, `SELECT id FROM timeline_chunk WHERE room_id = $1 AND prev_batch = 'p_inner'`, sendTestRoom).Scan(&innerID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Exec(ctx, `UPDATE timeline_chunk SET next_chunk = $1 WHERE id = $2`, innerID, gap.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Exec(ctx, `UPDATE timeline_chunk SET prev_chunk = $1 WHERE id = $2`, innerID, gap.NextChunk.Int64); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"start":"p_mid","end":"p_mid_2","chunk":[
			{"type":"m.room.message","room_id":"!room:example.org","event_id":"$5","origin_server_ts":5,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
		]}`))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	// Paginate specifically against gap p_mid (strictly before p_inner).
	resp, err := h.PaginateServer(ctx, sendTestRoom, database.TimelinePos{Rank: gap.SortRank + 1, Seq: 1}, 10, false)
	if err != nil {
		t.Fatalf("PaginateServer: %v", err)
	}
	if len(resp.RebalancedRanks) == 0 {
		t.Fatalf("expected non-empty RebalancedRanks on PaginationResponse")
	}
	if len(rebalanced) != 1 || rebalanced[0].RoomID != sendTestRoom || len(rebalanced[0].RankMap) == 0 {
		t.Fatalf("emitted TimelineRebalanced = %+v, want 1 event for %s", rebalanced, sendTestRoom)
	}
	if len(resp.Events) != 1 || resp.Events[0].ID != "$5" || resp.Events[0].TimelinePos.IsZero() {
		t.Fatalf("paginated events = %+v, want [$5] with valid TimelinePos", resp.Events)
	}
}

func TestPaginateForwardStitchesGapUsingContextBootstrapAndNextBatch(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1, 2))
	if err := h.DB.Timeline.SetLeadingGap(ctx, sendTestRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatal(err)
	}
	syncJoined(t, h, ctx, timelineJSON(true, "gap_back", 7, 8))

	localCtx, hasOlder, hasNewer, found, err := h.GetLocalEventContext(ctx, sendTestRoom, "$2", 10)
	if err != nil || !found || localCtx == nil || localCtx.Event == nil {
		t.Fatalf("GetLocalEventContext($2) = (%+v, found=%v, err=%v)", localCtx, found, err)
	}
	if hasOlder || !hasNewer {
		t.Fatalf("local bounds = (hasOlder=%v, hasNewer=%v), want (false, true)", hasOlder, hasNewer)
	}
	if len(localCtx.Before) != 1 || localCtx.Before[0].ID != "$1" || len(localCtx.After) != 0 {
		t.Fatalf("local context before=%+v after=%+v, want [$1] / []", localCtx.Before, localCtx.After)
	}

	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/context/"):
			calls = append(calls, "ctx:"+r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
			_, _ = w.Write([]byte(`{"start":"b0","end":"fwd_1","event":{"type":"m.room.message","room_id":"!room:example.org","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},"events_before":[],"events_after":[]}`))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			key := r.URL.Query().Get("dir") + ":" + r.URL.Query().Get("from")
			calls = append(calls, key)
			switch key {
			case "f:fwd_1":
				_, _ = w.Write([]byte(`{"start":"fwd_1","end":"fwd_2","chunk":[
					{"type":"m.room.message","room_id":"!room:example.org","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
					{"type":"m.room.message","room_id":"!room:example.org","event_id":"$4","origin_server_ts":4,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
				]}`))
			case "f:fwd_2":
				_, _ = w.Write([]byte(`{"start":"fwd_2","end":"fwd_3","chunk":[
					{"type":"m.room.message","room_id":"!room:example.org","event_id":"$5","origin_server_ts":5,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
					{"type":"m.room.message","room_id":"!room:example.org","event_id":"$6","origin_server_ts":6,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
					{"type":"m.room.message","room_id":"!room:example.org","event_id":"$7","origin_server_ts":7,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
				]}`))
			default:
				t.Errorf("unexpected /messages %s", key)
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	// Page 1: bootstraps next_batch via /context($2, limit=0) and fetches $3, $4.
	p1, err := h.PaginateForward(ctx, sendTestRoom, localCtx.Event.TimelinePos, 2)
	if err != nil {
		t.Fatalf("PaginateForward p1: %v", err)
	}
	if !p1.FromServer || !p1.HasMore || len(p1.Events) != 2 || p1.Events[0].ID != "$3" || p1.Events[1].ID != "$4" {
		t.Fatalf("p1 = %+v (fromServer=%v hasMore=%v), want [$3 $4]", p1.Events, p1.FromServer, p1.HasMore)
	}

	// Page 2: reuses persisted next_batch=fwd_2 (no second /context call), fetches $5, $6, sees $7, closes gap.
	p2, err := h.PaginateForward(ctx, sendTestRoom, p1.Events[1].TimelinePos, 3)
	if err != nil {
		t.Fatalf("PaginateForward p2: %v", err)
	}
	if !p2.FromServer || !p2.HasMore || len(p2.Events) != 2 || p2.Events[0].ID != "$5" || p2.Events[1].ID != "$6" {
		t.Fatalf("p2 = %+v (fromServer=%v hasMore=%v), want [$5 $6]", p2.Events, p2.FromServer, p2.HasMore)
	}

	// Page 3: reads stitched newer chunk [$7 $8] locally with 0 server calls.
	p3, err := h.PaginateForward(ctx, sendTestRoom, p2.Events[1].TimelinePos, 10)
	if err != nil {
		t.Fatalf("PaginateForward p3: %v", err)
	}
	if p3.FromServer || p3.HasMore || len(p3.Events) != 2 || p3.Events[0].ID != "$7" || p3.Events[1].ID != "$8" {
		t.Fatalf("p3 = %+v (fromServer=%v hasMore=%v), want local [$7 $8] HasMore=false", p3.Events, p3.FromServer, p3.HasMore)
	}

	wantCalls := []string{"ctx:$2", "f:fwd_1", "f:fwd_2"}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("server calls = %v, want %v", calls, wantCalls)
	}
	if got, want := storedTimeline(t, h, ctx), eventIDs(1, 2, 3, 4, 5, 6, 7, 8); !slices.Equal(got, want) {
		t.Fatalf("stitched timeline = %v, want %v", got, want)
	}
}

func TestPaginateForwardConsumesContextEventsAfterWithoutSkipping(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineJSON(false, "p0", 1, 2))
	if err := h.DB.Timeline.SetLeadingGap(ctx, sendTestRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatal(err)
	}
	syncJoined(t, h, ctx, timelineJSON(true, "gap_back", 6, 7))

	localCtx, _, _, found, err := h.GetLocalEventContext(ctx, sendTestRoom, "$2", 10)
	if err != nil || !found {
		t.Fatalf("GetLocalEventContext($2) found=%v err=%v", found, err)
	}

	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/context/"):
			calls = append(calls, "ctx:limit="+r.URL.Query().Get("limit"))
			_, _ = w.Write([]byte(`{"start":"b0","end":"fwd_after_4","event":{"type":"m.room.message","room_id":"!room:example.org","event_id":"$2","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},"events_before":[],"events_after":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$3","origin_server_ts":3,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$4","origin_server_ts":4,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			calls = append(calls, r.URL.Query().Get("dir")+":"+r.URL.Query().Get("from"))
			_, _ = w.Write([]byte(`{"start":"fwd_after_4","end":"fwd_after_6","chunk":[
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$5","origin_server_ts":5,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
				{"type":"m.room.message","room_id":"!room:example.org","event_id":"$6","origin_server_ts":6,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.Client.HomeserverURL = u
	h.Client.Client = srv.Client()

	p1, err := h.PaginateForward(ctx, sendTestRoom, localCtx.Event.TimelinePos, 4)
	if err != nil {
		t.Fatalf("PaginateForward p1: %v", err)
	}
	if len(p1.Events) != 2 || p1.Events[0].ID != "$3" || p1.Events[1].ID != "$4" || !p1.HasMore {
		t.Fatalf("p1 = %+v (hasMore=%v), want [$3 $4] directly from /context events_after", p1.Events, p1.HasMore)
	}
	p2, err := h.PaginateForward(ctx, sendTestRoom, p1.Events[1].TimelinePos, 4)
	if err != nil {
		t.Fatalf("PaginateForward p2: %v", err)
	}
	if len(p2.Events) != 1 || p2.Events[0].ID != "$5" || !p2.HasMore {
		t.Fatalf("p2 = %+v (hasMore=%v), want [$5] closing gap at $6", p2.Events, p2.HasMore)
	}
	if want := []string{"ctx:limit=4", "f:fwd_after_4"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	if got, want := storedTimeline(t, h, ctx), eventIDs(1, 2, 3, 4, 5, 6, 7); !slices.Equal(got, want) {
		t.Fatalf("stitched timeline = %v, want %v", got, want)
	}
}
