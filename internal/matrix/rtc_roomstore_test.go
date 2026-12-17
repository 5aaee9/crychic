// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

func TestRoomStateMembers(t *testing.T) {
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!room:x")
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	set := func(sender id.UserID, typ event.Type, key, raw string) {
		t.Helper()
		row, err := db.Event.Upsert(ctx, &database.Event{RoomID: room, ID: id.EventID("$" + typ.Type + key), Sender: sender, Type: typ.Type, StateKey: &key, Timestamp: jsontime.UM(now), Content: []byte(raw), Unsigned: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		if err = db.CurrentState.Set(ctx, room, typ, key, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	s.ignoredUsers.Store(&map[id.UserID]struct{}{"@ignored:x": {}})
	created := now.UnixMilli() - 10000
	for _, user := range []id.UserID{"@a:x", "@ignored:x", "@absent:x"} {
		if user != "@absent:x" {
			set(user, event.StateMember, string(user), `{"membership":"join"}`)
		}
		set(user, hicli.StateCallMember, string(user), fmt.Sprintf(`{"memberships":[{"application":"m.call","device_id":"D","created_ts":%d},{"application":"m.call","device_id":"B","created_ts":%d,"foci_active":[{"type":"livekit","livekit_service_url":"https://oldest"}]}]}`, created-1, created))
	}
	set("@a:x", hicli.StateCallMember, rtcwire.StateKey("@a:x", "D"), fmt.Sprintf(`{"application":"m.call","device_id":"D","membershipID":"new","created_ts":%d,"expires":60000}`, created+1))
	got, err := s.roomStateMembers(ctx, room)
	if err != nil || len(got) != 2 || got[0].Content.Member.DeviceID != "B" || got[1].Content.Member.ID != "new" || got[1].Event.ExpiresAt.UnixMilli() != created+60001 {
		t.Fatalf("members: %+v, %v", got, err)
	}
	if tr, ok := got[1].Content.LiveKitTransport(); !ok || tr.LegacyURL != "https://oldest" {
		t.Fatalf("focus: %+v", tr)
	}

	// A state call is joinable without a sticky slot. Opening a sibling slot
	// while this device is connected cannot change its recipient set.
	slot, participants := s.roomCallSlot(ctx, room, false, nil)
	if slot.eventType != rtcwire.RoomStateEvent || len(participants) != 2 {
		t.Fatalf("state call: %+v %d", slot, len(participants))
	}
	s.call = &CallSession{RoomID: room, slot: slot}
	set("@a:x", event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, `{"status":"open","application":{"type":"m.call"}}`)
	join := callMemberEvent("$sticky", "@a:x", "sticky", rtcwire.Joined, now, false)
	pinned, participants := s.roomCallSlot(ctx, room, false, []StickyEvent{join})
	if pinned != slot || len(participants) != 2 {
		t.Fatal("changed signaling while connected")
	}
	s.call = nil
	sticky, participants := s.roomCallSlot(ctx, room, false, []StickyEvent{join})
	if sticky.id != rtcwire.ElementSlot || len(participants) != 1 || participants[0].Content.Member.ID != "sticky" {
		t.Fatal("merged state and sticky members")
	}
	s.call = &CallSession{RoomID: room, slot: sticky}
	pinned, participants = s.roomCallSlot(ctx, room, false, nil)
	if pinned != sticky || len(participants) != 0 {
		t.Fatal("state membership entered sticky call")
	}
}

func TestRoomStateHangupDismissesIncomingCallWithStickySlot(t *testing.T) {
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!room:x")
	const self, caller = id.UserID("@me:x"), id.UserID("@caller:x")
	s.client.Client.UserID = self
	s.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[room] = &state.Room{ID: room, Name: "Caller", DMUserID: caller}
	})
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	s.sticky.now = func() time.Time { return now.Add(time.Second) }

	setState := func(evtID id.EventID, sender id.UserID, typ event.Type, key string, ts time.Time, raw string) {
		t.Helper()
		row, err := db.Event.Upsert(ctx, &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: typ.Type, StateKey: &key,
			Timestamp: jsontime.UM(ts), Content: []byte(raw), Unsigned: []byte("{}"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CurrentState.Set(ctx, room, typ, key, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	setState("$m1", self, event.StateMember, string(self), now, `{"membership":"join"}`)
	setState("$m2", caller, event.StateMember, string(caller), now, `{"membership":"join"}`)
	// A stale open sticky slot exists in the room alongside the Room State call.
	setState("$slot", self, event.Type{Type: rtcwire.Unstable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, now.Add(-time.Hour), `{"status":"open","application":{"type":"m.call"}}`)

	stateKey := rtcwire.StateKey(string(caller), "DEV1")
	joinRaw, err := rtcwire.EncodeJoin(string(caller), "DEV1", string(room), "https://lk.example.org", "", rtcwire.FocusSelectionOldest, now.UnixMilli(), rtcwire.DefaultExpiresMS)
	if err != nil {
		t.Fatal(err)
	}
	setState("$calljoin", caller, hicli.StateCallMember, stateKey, now, string(joinRaw))

	invContent := rtcwire.NewInvite(rtcwire.ElementSlot, &event.Mentions{UserIDs: []id.UserID{self}}, now)
	invRaw, _ := json.Marshal(invContent)
	s.trackCallActions(room, []*database.Event{{
		RoomID: room, ID: "$inv1", Sender: caller, Type: rtcwire.InviteType,
		Timestamp: jsontime.UM(now), Content: invRaw,
	}})

	s.refreshRoomCall(ctx, room)
	s.store.WithRLock(func(st *state.Store) {
		if _, ok := st.IncomingCalls[room]; !ok {
			t.Fatal("incoming call not published while caller joined")
		}
	})

	// Caller hangs up by replacing their Room State call member with {}.
	setState("$callleave", caller, hicli.StateCallMember, stateKey, now.Add(500*time.Millisecond), "{}")
	s.refreshRoomCall(ctx, room)
	s.store.WithRLock(func(st *state.Store) {
		if _, ok := st.IncomingCalls[room]; ok {
			t.Fatal("incoming call stayed active after Room State hangup")
		}
	})
}

func TestRoomStateBeginCallFocusSelection(t *testing.T) {
	for _, tc := range []struct {
		name          string
		callerFocus   string
		hasOwnService bool
		wantService   string
		wantFocus     string
	}{
		{
			name:          "multi_sfu publishes on own service",
			callerFocus:   rtcwire.FocusSelectionMultiSFU,
			hasOwnService: true,
			wantService:   "https://jwt.unredacted.org",
			wantFocus:     rtcwire.FocusSelectionMultiSFU,
		},
		{
			name:          "multi_sfu falls back to caller service without local service",
			callerFocus:   rtcwire.FocusSelectionMultiSFU,
			hasOwnService: false,
			wantService:   "https://jwt.qaq.li",
			wantFocus:     rtcwire.FocusSelectionMultiSFU,
		},
		{
			name:          "oldest_membership publishes on oldest caller service",
			callerFocus:   rtcwire.FocusSelectionOldest,
			hasOwnService: true,
			wantService:   "https://jwt.qaq.li",
			wantFocus:     rtcwire.FocusSelectionOldest,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.hasOwnService && r.URL.Path == "/_matrix/client/v1/rtc/transports" {
					io.WriteString(w, `{"transports":[{"type":"livekit","livekit_service_url":"https://jwt.unredacted.org","url":"wss://lk.unredacted.org"}]}`)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			s := newHicliTestService(t, http.NotFoundHandler())
			hsURL, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			s.client.Client.Client = srv.Client()
			s.client.Client.HomeserverURL = hsURL
			s.client.Client.SpecVersions = stableRTCVersions()
			s.serverCaps.DelayedEvents = DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour}
			self := id.UserID("@me:" + strings.TrimPrefix(srv.URL, "https://"))
			const caller = id.UserID("@alice:qaq.li")
			const room = id.RoomID("!fed:qaq.li")
			s.client.Client.UserID = self
			s.client.Client.DeviceID = "MYDEV"
			s.store.WithLock(func(st *state.Store) {
				st.Account.UserID = self
				st.Rooms[room] = &state.Room{ID: room, Name: "Fed"}
			})
			ctx, db := t.Context(), s.client.DB
			if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
				t.Fatal(err)
			}
			now := time.Now().Truncate(time.Millisecond)
			s.sticky.now = func() time.Time { return now.Add(time.Second) }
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
			setState("$m1", self, event.StateMember, string(self), `{"membership":"join"}`)
			setState("$m2", caller, event.StateMember, string(caller), `{"membership":"join"}`)
			joinRaw, err := rtcwire.EncodeJoin(string(caller), "DEV1", string(room), "https://jwt.qaq.li", "", tc.callerFocus, now.UnixMilli(), rtcwire.DefaultExpiresMS)
			if err != nil {
				t.Fatal(err)
			}
			setState("$call", caller, hicli.StateCallMember, rtcwire.StateKey(string(caller), "DEV1"), string(joinRaw))

			c, err := s.BeginCall(ctx, room)
			if err != nil {
				t.Fatalf("BeginCall: %v", err)
			}
			if !c.UsesRoomState() || c.SFU.ServiceURL != tc.wantService || c.roomFocusSelection != tc.wantFocus {
				t.Fatalf("got roomState=%v service=%q focus=%q, want service=%q focus=%q", c.UsesRoomState(), c.SFU.ServiceURL, c.roomFocusSelection, tc.wantService, tc.wantFocus)
			}
			dual := CallSFU{URL: "wss://lk.example", ServiceURL: "https://jwt.example/"}
			if got := c.SFUKey(dual); got != "https://jwt.example" {
				t.Fatalf("room-state SFUKey: got %q", got)
			}
			stickySess := &CallSession{slot: callSlotState{id: rtcwire.ElementSlot}}
			if got := stickySess.SFUKey(dual); got != "wss://lk.example" {
				t.Fatalf("sticky SFUKey: got %q", got)
			}
		})
	}
}

func TestBeginCallTransportOrderAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name           string
		transportsBody string
		preOpenSlot    bool
		wantErr        bool
		wantRoomState  bool
		wantServiceURL string
	}{
		{
			name:           "no transport does not open slot",
			transportsBody: `{"transports":[]}`,
			wantErr:        true,
		},
		{
			name:           "legacy-only transport falls back to room state without opening slot",
			transportsBody: `{"transports":[{"type":"livekit","livekit_service_url":"https://jwt.example.org"}]}`,
			wantRoomState:  true,
			wantServiceURL: "https://jwt.example.org",
		},
		{
			name:           "legacy-only transport falls back even with existing open empty slot",
			transportsBody: `{"transports":[{"type":"livekit","livekit_service_url":"https://jwt.example.org"}]}`,
			preOpenSlot:    true,
			wantRoomState:  true,
			wantServiceURL: "https://jwt.example.org",
		},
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
			s.serverCaps.DelayedEvents = DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour}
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

			c, err := s.BeginCall(ctx, room)
			if slotPut {
				t.Fatal("BeginCall wrote rtc.slot state event before confirming a sticky transport")
			}
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("BeginCall: %v", err)
			}
			if c.UsesRoomState() != tc.wantRoomState || c.SFU.ServiceURL != tc.wantServiceURL {
				t.Fatalf("got roomState=%v service=%q, want roomState=%v service=%q", c.UsesRoomState(), c.SFU.ServiceURL, tc.wantRoomState, tc.wantServiceURL)
			}
		})
	}
}

func TestRoomStateBeginCallMediaURLOnly(t *testing.T) {
	var gotTokenReq mautrix.ReqRTCLivekitGetToken
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_matrix/client/v1/rtc/transports":
			io.WriteString(w, `{"transports":[{"type":"m.livekit","url":"wss://lk.qaq.li"}]}`)
		case "/_matrix/client/v1/rtc/livekit/get_token":
			_ = json.UnmarshalRead(r.Body, &gotTokenReq)
			io.WriteString(w, `{"jwt":"tok-v1"}`)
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
	s.serverCaps.DelayedEvents = DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour}
	selfHS := strings.TrimPrefix(srv.URL, "https://")
	self := id.UserID("@me:" + selfHS)
	caller := id.UserID("@alice:" + selfHS)
	const room = id.RoomID("!qaq:x")
	s.client.Client.UserID = self
	s.client.Client.DeviceID = "MYDEV"
	s.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[room] = &state.Room{ID: room, Name: "DM"}
	})
	ctx, db := t.Context(), s.client.DB
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	s.sticky.now = func() time.Time { return now.Add(time.Second) }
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
	setState("$m1", self, event.StateMember, string(self), `{"membership":"join"}`)
	setState("$m2", caller, event.StateMember, string(caller), `{"membership":"join"}`)
	joinRaw, err := rtcwire.EncodeJoin(string(caller), "DEV1", string(room), "", "wss://lk.qaq.li", rtcwire.FocusSelectionMultiSFU, now.UnixMilli(), rtcwire.DefaultExpiresMS)
	if err != nil {
		t.Fatal(err)
	}
	setState("$call", caller, hicli.StateCallMember, rtcwire.StateKey(string(caller), "DEV1"), string(joinRaw))

	c, err := s.BeginCall(ctx, room)
	if err != nil {
		t.Fatalf("BeginCall: %v", err)
	}
	if !c.UsesRoomState() || c.SFU.URL != "wss://lk.qaq.li" || c.SFU.ServiceURL != "" {
		t.Fatalf("session SFU = %+v (roomState=%v)", c.SFU, c.UsesRoomState())
	}
	endpoint, tok, err := s.CallToken(ctx, c, c.SFU)
	if err != nil || endpoint != "wss://lk.qaq.li" || tok != "tok-v1" {
		t.Fatalf("CallToken = %q %q %v", endpoint, tok, err)
	}
	if gotTokenReq.SlotID != rtcwire.ElementSlot || gotTokenReq.URL != "wss://lk.qaq.li" || gotTokenReq.MemberID != c.MemberID {
		t.Fatalf("get_token req = %+v", gotTokenReq)
	}
}

func TestStickyMembersWithoutSlotStateEvent(t *testing.T) {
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

	slot, members := s.roomCallSlot(ctx, room, false, []StickyEvent{join})
	if !slot.open || slot.exists || slot.id != rtcwire.ElementSlot || len(members) != 1 {
		t.Fatalf("implicit sticky call: slot=%+v members=%d", slot, len(members))
	}

	// Explicitly closing the slot must still reject sticky members on that slot.
	setState("$close", "@a:x", event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, rtcwire.ElementSlot, `{"status":"closed","application":{"type":"m.call"}}`)
	slot, members = s.roomCallSlot(ctx, room, false, []StickyEvent{join})
	if !slot.exists || slot.open || len(members) != 0 {
		t.Fatalf("closed slot admitted members: slot=%+v members=%d", slot, len(members))
	}
}

func TestLoadRestoresStickyCall(t *testing.T) {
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
