// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"
)

func TestBeginCallWithoutCallServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		transportsBody string
		preOpenSlot    bool
	}{
		{name: "no transport", transportsBody: `{"transports":[]}`},
		{name: "only a legacy service", transportsBody: `{"transports":[{"type":"livekit","livekit_service_url":"https://jwt.example.org"}]}`, preOpenSlot: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slotPut := false
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/_matrix/client/v1/rtc/transports":
					io.WriteString(w, tc.transportsBody)
				case strings.Contains(r.URL.Path, "/state/org.matrix.msc4143.rtc.slot/"):
					slotPut = true
					io.WriteString(w, `{"event_id":"$slot"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			s := newHicliTestService(t, http.NotFoundHandler())
			hsURL, _ := url.Parse(srv.URL)
			s.client.Client.Client = srv.Client()
			s.client.Client.HomeserverURL = hsURL
			s.client.Client.SpecVersions = stableRTCVersions()
			s.serverCaps.DelayedEvents = delayed.Support{API: delayed.Stable, MaxDelay: time.Hour}
			self := id.UserID("@me:" + strings.TrimPrefix(srv.URL, "https://"))
			const room = id.RoomID("!r:x")
			s.client.Client.UserID = self
			s.client.Client.DeviceID = "MYDEV"
			s.store.WithLock(func(st *state.Store) {
				st.Account.UserID = self
				st.Rooms[room] = &state.Room{ID: room, Name: "Test"}
			})
			ctx, db := t.Context(), s.client.DB
			if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
				t.Fatal(err)
			}
			if tc.preOpenSlot {
				key := rtcwire.ElementSlot
				row, err := db.Event.Upsert(ctx, &database.Event{
					RoomID: room, ID: "$open", Sender: self, Type: rtcwire.Unstable.Slot, StateKey: &key,
					Timestamp: jsontime.UM(time.Now()), Content: []byte(`{"status":"open","application":{"type":"m.call"}}`), Unsigned: []byte("{}"),
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := db.CurrentState.Set(ctx, room, event.Type{Type: rtcwire.Unstable.Slot, Class: event.StateEventType}, key, row, ""); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := s.calls.BeginCall(ctx, room); !errors.Is(err, ErrDirectCallsDisabled) {
				t.Fatalf("BeginCall: err = %v, want ErrDirectCallsDisabled", err)
			}
			if slotPut {
				t.Fatal("BeginCall opened the slot without a call server")
			}
		})
	}
}

func TestStickyMembersWithoutSlotStateEvent(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!noslot:x")
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	setState := func(evtID id.EventID, sender id.UserID, typ event.Type, key, raw string) {
		t.Helper()
		row, err := db.Event.Upsert(ctx, &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: typ.Type, StateKey: &key,
			Timestamp: jsontime.UM(now), Content: []byte(raw), Unsigned: []byte("{}"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CurrentState.Set(ctx, room, typ, key, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	setState("$m1", "@a:x", event.StateMember, "@a:x", `{"membership":"join"}`)
	join := callMemberEvent("$sticky", "@a:x", "m1", rtcwire.Joined, now, false)

	slot, members := s.calls.roomCallSlot(ctx, room, false, []sticky.Event{join})
	if !slot.open || slot.exists || slot.id != rtcwire.ElementSlot || len(members) != 1 {
		t.Fatalf("implicit sticky call: slot=%+v members=%d", slot, len(members))
	}

	// Explicitly closing the slot must still reject sticky members on that slot.
	setState("$close", "@a:x", event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, `{"status":"closed","application":{"type":"m.call"}}`)
	slot, members = s.calls.roomCallSlot(ctx, room, false, []sticky.Event{join})
	if !slot.exists || slot.open || len(members) != 0 {
		t.Fatalf("closed slot admitted members: slot=%+v members=%d", slot, len(members))
	}
}

func TestLoadRestoresStickyCall(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!stored:x")
	now := time.Now()
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id, room_type, sorting_timestamp) VALUES ($1, '', $2)", room, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	key := "@a:x"
	row, err := db.Event.Upsert(ctx, &database.Event{RoomID: room, ID: "$m", Sender: "@a:x", Type: event.StateMember.Type, StateKey: &key, Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CurrentState.Set(ctx, room, event.StateMember, key, row, "join"); err != nil {
		t.Fatal(err)
	}
	join := callMemberEvent("$call", "@a:x", "a1", rtcwire.Joined, now.Add(-time.Minute), false)
	if _, err = db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: join.EventID, Sender: join.Sender, Type: join.Type, Timestamp: jsontime.UM(join.Timestamp),
		Content: join.Content, Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	s.loadInitialFromDB(ctx)
	var call state.RoomCall
	s.store.WithRLock(func(st *state.Store) { call = st.Calls[room] })
	if len(call.Participants) != 1 || call.Participants[0].UserID != "@a:x" {
		t.Fatalf("stored call not restored: %+v", call)
	}
}
