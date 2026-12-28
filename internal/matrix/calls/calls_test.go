// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/hiclitest"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"
)

type testHost struct {
	delayed  delayed.Support
	incoming []state.IncomingCall
	ended    []id.RoomID
}

func (*testHost) IsIgnored(id.UserID) bool { return false }

func (h *testHost) DelayedEvents() delayed.Support { return h.delayed }

func (*testHost) Notify() {}

func (h *testHost) IncomingCall(in state.IncomingCall) { h.incoming = append(h.incoming, in) }

func (h *testHost) IncomingCallEnded(roomID id.RoomID) { h.ended = append(h.ended, roomID) }

func callsWithClient(client *hicli.HiClient) (*Calls, *testHost) {
	host := &testHost{}
	current := func() *hicli.HiClient { return client }
	prefs := func() *config.AccountPrefsStore { return nil }
	return New(host, current, state.NewStore(), prefs, zerolog.Nop(), sticky.New(current, host.IsIgnored), roomstate.New(current)), host
}

func newTestCalls(t *testing.T) (*Calls, *testHost) {
	t.Helper()
	return callsWithClient(hiclitest.New(t, "@me:example.org", http.NotFoundHandler()))
}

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

			s, host := newTestCalls(t)
			hsURL, _ := url.Parse(srv.URL)
			s.client().Client.Client = srv.Client()
			s.client().Client.HomeserverURL = hsURL
			s.client().Client.SpecVersions = stableRTCVersions()
			host.delayed = delayed.Support{API: delayed.Stable, MaxDelay: time.Hour}
			self := id.UserID("@me:" + strings.TrimPrefix(srv.URL, "https://"))
			const room = id.RoomID("!r:x")
			s.client().Client.UserID = self
			s.client().Client.DeviceID = "MYDEV"
			s.store.WithLock(func(st *state.Store) {
				st.Account.UserID = self
				st.Rooms[room] = &state.Room{ID: room, Name: "Test"}
			})
			ctx, db := t.Context(), s.client().DB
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

			if _, err := s.BeginCall(ctx, room); !errors.Is(err, ErrDirectCallsDisabled) {
				t.Fatalf("BeginCall: err = %v, want ErrDirectCallsDisabled", err)
			}
			if slotPut {
				t.Fatal("BeginCall opened the slot without a call server")
			}
		})
	}
}

func TestStickyMembersNeedASlotStateEvent(t *testing.T) {
	t.Parallel()
	s, _ := newTestCalls(t)
	ctx, db, room := t.Context(), s.client().DB, id.RoomID("!noslot:x")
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
	join := callMemberEvent("$sticky", "@a:x", "m1", event.RTCMembershipJoin, now, false)

	// MatrixRTC counts a member as left while no slot is open for it.
	slot, members := s.roomCallSlot(ctx, room, false, []sticky.Event{join})
	if slot.open || slot.exists || len(members) != 0 {
		t.Fatalf("member without a slot: slot=%+v members=%d", slot, len(members))
	}

	setState("$open", "@a:x", event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, `{"status":"open","application":{"type":"m.call"}}`)
	slot, members = s.roomCallSlot(ctx, room, false, []sticky.Event{join})
	if !slot.open || !slot.exists || slot.id != rtcwire.ElementSlot || len(members) != 1 {
		t.Fatalf("open slot: slot=%+v members=%d", slot, len(members))
	}

	// Explicitly closing the slot must still reject sticky members on that slot.
	setState("$close", "@a:x", event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, `{"status":"closed","application":{"type":"m.call"}}`)
	slot, members = s.roomCallSlot(ctx, room, false, []sticky.Event{join})
	if !slot.exists || slot.open || len(members) != 0 {
		t.Fatalf("closed slot admitted members: slot=%+v members=%d", slot, len(members))
	}
}
