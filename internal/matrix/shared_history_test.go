// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestRoomHistorySharing(t *testing.T) {
	t.Parallel()
	const room = id.RoomID("!r:example.org")
	tests := []struct {
		name      string
		encrypted bool
		hv        historyVisibility
		want      bool
	}{
		{"shared", true, historyVisibility{value: event.HistoryVisibilityShared, eventID: "$hv"}, true},
		{"world readable", true, historyVisibility{value: event.HistoryVisibilityWorldReadable, eventID: "$hv"}, true},
		{"no event defaults to shared", true, historyVisibility{}, true},
		{"invited", true, historyVisibility{value: event.HistoryVisibilityInvited, eventID: "$hv"}, false},
		{"joined", true, historyVisibility{value: event.HistoryVisibilityJoined, eventID: "$hv"}, false},
		{"unencrypted shared", false, historyVisibility{value: event.HistoryVisibilityShared, eventID: "$hv"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{
				store:             state.NewStore(),
				historyVisibility: map[id.RoomID]historyVisibility{room: tt.hv},
			}
			svc.store.WithLock(func(st *state.Store) {
				st.Rooms[room] = &state.Room{ID: room, IsEncrypted: tt.encrypted}
			})
			got := svc.RoomHistorySharing(room)
			if got.Shared != tt.want {
				t.Fatalf("Shared = %v, want %v", got.Shared, tt.want)
			}
			if got.Shared && got.EventID != tt.hv.eventID {
				t.Fatalf("EventID = %q, want %q", got.EventID, tt.hv.eventID)
			}
		})
	}
}

func TestRoomHistorySharingFollowsDBAndSync(t *testing.T) {
	t.Parallel()
	const room = id.RoomID("!r:example.org")
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := t.Context()
	if err := svc.client.DB.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Rooms[room] = &state.Room{ID: room, IsEncrypted: true}
	})
	put := func(eventID id.EventID, vis event.HistoryVisibility) *database.Event {
		t.Helper()
		key := ""
		ev := &database.Event{RoomID: room, ID: eventID, Sender: inviteSelf, Type: event.StateHistoryVisibility.Type, StateKey: &key, Timestamp: jsontime.UnixMilliNow(), Content: json.RawMessage(`{"history_visibility":"` + string(vis) + `"}`), Unsigned: json.RawMessage("{}")}
		row, err := svc.client.DB.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		ev.RowID = row
		if err := svc.client.DB.CurrentState.Set(ctx, room, event.StateHistoryVisibility, "", row, ""); err != nil {
			t.Fatal(err)
		}
		return ev
	}

	put("$joined", event.HistoryVisibilityJoined)
	if got := svc.RoomHistorySharing(room); got.Shared {
		t.Fatal("joined history read from the database should not be shared")
	}

	ev := put("$shared", event.HistoryVisibilityShared)
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
		room: {
			Events: []*database.Event{ev},
			State:  map[event.Type]map[string]database.EventRowID{event.StateHistoryVisibility: {"": ev.RowID}},
		},
	}})
	if got := svc.RoomHistorySharing(room); !got.Shared || got.EventID != "$shared" {
		t.Fatalf("after sync = %+v, want shared by $shared", got)
	}

	svc.applySyncComplete(&jsoncmd.SyncComplete{LeftRooms: []id.RoomID{room}})
	svc.mu.Lock()
	_, cached := svc.historyVisibility[room]
	svc.mu.Unlock()
	if cached {
		t.Fatal("leaving the room should drop its cached history visibility")
	}
}
