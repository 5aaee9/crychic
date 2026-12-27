// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/id"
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
			room, err := h.DB.Room.Get(ctx, sendTestRoom)
			if err != nil {
				t.Fatal(err)
			}
			if room.PrevBatch != tc.prevBatch {
				t.Errorf("prev_batch = %q, want %q", room.PrevBatch, tc.prevBatch)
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
