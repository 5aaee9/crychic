// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func syncJoined(t *testing.T, h *HiClient, ctx context.Context, raw string) {
	t.Helper()
	var joined mautrix.SyncJoinedRoom
	if err := json.Unmarshal([]byte(raw), &joined); err != nil {
		t.Fatal(err)
	}
	if err := h.processSyncJoinedRoom(ctx, sendTestRoom, &joined, nil); err != nil {
		t.Fatal(err)
	}
}

func currentStateID(t *testing.T, h *HiClient, ctx context.Context, evtType event.Type, stateKey string) id.EventID {
	t.Helper()
	evt, err := h.DB.CurrentState.Get(ctx, sendTestRoom, evtType, stateKey)
	if err != nil {
		t.Fatal(err)
	} else if evt == nil {
		return ""
	}
	return evt.ID
}

func roomName(t *testing.T, h *HiClient, ctx context.Context) string {
	t.Helper()
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || room == nil {
		t.Fatalf("room: %v %v", room, err)
	}
	if room.Name == nil {
		return ""
	}
	return *room.Name
}

func TestStateAfterWinsOverTimeline(t *testing.T) {
	h, ctx, sc := leftClient(t)
	// The timeline renames the room twice, but state resolution kept the
	// first name, so state_after carries that one.
	syncJoined(t, h, ctx, `{
		"timeline":{"events":[
			{"type":"m.room.name","state_key":"","event_id":"$a","origin_server_ts":1,"sender":"@m:x","content":{"name":"Kept"}},
			{"type":"m.room.message","event_id":"$m","origin_server_ts":2,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.name","state_key":"","event_id":"$b","origin_server_ts":3,"sender":"@m:x","content":{"name":"Rejected"}}
		]},
		"state_after":{"events":[
			{"type":"m.room.name","state_key":"","event_id":"$a","origin_server_ts":1,"sender":"@m:x","content":{"name":"Kept"}}
		]}
	}`)
	if got := currentStateID(t, h, ctx, event.StateRoomName, ""); got != "$a" {
		t.Fatalf("current name event = %q, want $a", got)
	}
	if got := roomName(t, h, ctx); got != "Kept" {
		t.Fatalf("room name = %q, want Kept", got)
	}
	sr := sc.Rooms[sendTestRoom]
	if sr == nil {
		t.Fatal("no room in sync payload")
	}
	if len(sr.Timeline) != 3 {
		t.Fatalf("timeline has %d events, want 3", len(sr.Timeline))
	}
	if len(sr.Events) != 3 {
		t.Fatalf("payload has %d events, want each once", len(sr.Events))
	}
	names := sr.State[event.StateRoomName]
	if len(names) != 1 || names[""] != sr.Timeline[0].Event {
		t.Fatalf("changed state = %v, want only the kept name", sr.State)
	}
}

func TestStateAfterIgnoresTimelineState(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{"state_after":{"events":[
		{"type":"m.room.name","state_key":"","event_id":"$old","origin_server_ts":1,"sender":"@m:x","content":{"name":"Old"}}
	]}}`)
	// An empty state_after means nothing changed, even though the timeline
	// has a state event.
	syncJoined(t, h, ctx, `{
		"timeline":{"events":[
			{"type":"m.room.name","state_key":"","event_id":"$new","origin_server_ts":2,"sender":"@m:x","content":{"name":"New"}}
		]},
		"state_after":{"events":[]}
	}`)
	if got := currentStateID(t, h, ctx, event.StateRoomName, ""); got != "$old" {
		t.Fatalf("current name event = %q, want $old", got)
	}
	if got := roomName(t, h, ctx); got != "Old" {
		t.Fatalf("room name = %q, want Old", got)
	}
}

func TestTimelineStateWithoutStateAfter(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{
		"state":{"events":[
			{"type":"m.room.name","state_key":"","event_id":"$old","origin_server_ts":1,"sender":"@m:x","content":{"name":"Old"}}
		]},
		"timeline":{"events":[
			{"type":"m.room.name","state_key":"","event_id":"$new","origin_server_ts":2,"sender":"@m:x","content":{"name":"New"}}
		]}
	}`)
	if got := currentStateID(t, h, ctx, event.StateRoomName, ""); got != "$new" {
		t.Fatalf("current name event = %q, want $new", got)
	}
}

func TestLeftRoomStateAfter(t *testing.T) {
	h, ctx, sc := leftClient(t)
	syncJoined(t, h, ctx, `{"timeline":{"events":[
		{"type":"m.room.message","event_id":"$m","origin_server_ts":1,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
	]}}`)
	var left mautrix.SyncLeftRoom
	if err := json.Unmarshal([]byte(`{"state_after":{"events":[
		{"type":"m.room.name","state_key":"","event_id":"$n","origin_server_ts":2,"sender":"@m:x","content":{"name":"Before Leaving"}},
		{"type":"m.room.member","state_key":"@test:example.org","event_id":"$l","origin_server_ts":3,"sender":"@m:x","content":{"membership":"leave","reason":"bye"},"unsigned":{"prev_content":{"membership":"join"}}}
	]}}`), &left); err != nil {
		t.Fatal(err)
	}
	if err := h.processSyncLeftRoom(ctx, sendTestRoom, &left, nil); err != nil {
		t.Fatal(err)
	}
	if len(sc.ArchivedRooms) != 1 || sc.ArchivedRooms[0].Leave.Reason != "bye" {
		t.Fatalf("archive: %+v", sc.ArchivedRooms)
	}
	if got := currentStateID(t, h, ctx, event.StateRoomName, ""); got != "$n" {
		t.Fatalf("current name event = %q, want $n", got)
	}
	if got := currentStateID(t, h, ctx, event.StateMember, "@test:example.org"); got != "$l" {
		t.Fatalf("own membership event = %q, want $l", got)
	}
}

func TestSyncLoopRequestsStateAfter(t *testing.T) {
	var syncQuery, filterQuery atomic.Pointer[url.Values]
	client := newSyncTestClient(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		query := req.URL.Query()
		switch {
		case strings.HasSuffix(req.URL.Path, "/filter"):
			filterQuery.Store(&query)
			_, _ = w.Write([]byte(`{"filter_id":"f"}`))
		case strings.HasSuffix(req.URL.Path, "/v3/sync"):
			syncQuery.Store(&query)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_TOKEN","error":"Invalid access token"}`))
		default:
			http.NotFound(w, req)
		}
	})
	client.Sync()
	if q := syncQuery.Load(); q == nil || q.Get("use_state_after") != "true" {
		t.Fatalf("sync query = %v, want use_state_after=true", q)
	}
	if q := filterQuery.Load(); q == nil || q.Has("use_state_after") {
		t.Fatalf("filter query = %v, want no use_state_after", q)
	}
}

func TestStateAfterParamOnlyOnMarkedSync(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		path   string
		marked bool
		want   bool
	}{
		{"marked sync", http.MethodGet, "/_matrix/client/v3/sync", true, true},
		{"unmarked sync", http.MethodGet, "/_matrix/client/v3/sync", false, false},
		{"other request", http.MethodGet, "/_matrix/client/v3/rooms/!r:x/messages", true, false},
		{"sliding sync", http.MethodPost, "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.marked {
				ctx = withStateAfter(ctx)
			}
			req := httptest.NewRequestWithContext(ctx, tc.method, "https://example.org"+tc.path+"?since=s1", nil)
			addStateAfterParam(req)
			addStateAfterParam(req)
			if got := req.URL.Query().Get("use_state_after") == "true"; got != tc.want {
				t.Fatalf("use_state_after set = %v, want %v (query %q)", got, tc.want, req.URL.RawQuery)
			}
			if req.URL.Query().Get("since") != "s1" || len(req.URL.Query()["use_state_after"]) > 1 {
				t.Fatalf("query changed unexpectedly: %q", req.URL.RawQuery)
			}
		})
	}
}
