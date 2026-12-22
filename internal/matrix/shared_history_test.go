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
	"crychic/internal/matrix/roomstate"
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
		hv        roomstate.HistoryVisibility
		want      bool
	}{
		{"shared", true, roomstate.HistoryVisibility{Value: event.HistoryVisibilityShared, EventID: "$hv"}, true},
		{"world readable", true, roomstate.HistoryVisibility{Value: event.HistoryVisibilityWorldReadable, EventID: "$hv"}, true},
		{"no event defaults to shared", true, roomstate.HistoryVisibility{}, true},
		{"invited", true, roomstate.HistoryVisibility{Value: event.HistoryVisibilityInvited, EventID: "$hv"}, false},
		{"joined", true, roomstate.HistoryVisibility{Value: event.HistoryVisibilityJoined, EventID: "$hv"}, false},
		{"unencrypted shared", false, roomstate.HistoryVisibility{Value: event.HistoryVisibilityShared, EventID: "$hv"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{
				store:     state.NewStore(),
				roomState: testRoomState(nil),
			}
			key := ""
			svc.roomState.Put(room, &database.Event{
				ID: tt.hv.EventID, Type: event.StateHistoryVisibility.Type, StateKey: &key,
				Content: []byte(`{"history_visibility":"` + string(tt.hv.Value) + `"}`),
			})
			svc.store.WithLock(func(st *state.Store) {
				st.Rooms[room] = &state.Room{ID: room, IsEncrypted: tt.encrypted}
			})
			got := svc.RoomHistorySharing(room)
			if got.Shared != tt.want {
				t.Fatalf("Shared = %v, want %v", got.Shared, tt.want)
			}
			if got.Shared && got.EventID != tt.hv.EventID {
				t.Fatalf("EventID = %q, want %q", got.EventID, tt.hv.EventID)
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
	put("$later", event.HistoryVisibilityJoined)
	if hv, _ := svc.roomState.HistoryVisibility(room); hv.EventID != "$later" {
		t.Fatal("leaving the room should drop its cached history visibility")
	}
}
