// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

// A homeserver without sticky events joins a sticky call it learned of from a
// plain membership, instead of opening a separate room-state call, and sends
// its own membership as a plain event.
func TestBeginCallJoinsStickyCallWithoutStickyEvents(t *testing.T) {
	var mu sync.Mutex
	var sends []*url.URL
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_matrix/client/v1/rtc/transports":
			io.WriteString(w, `{"transports":[{"type":"m.livekit","url":"wss://lk.example"}]}`)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			io.WriteString(w, `{"chunk":[],"start":"s"}`)
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/send/"):
			mu.Lock()
			sends = append(sends, r.URL)
			mu.Unlock()
			io.WriteString(w, `{"event_id":"$sent"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := newHicliTestService(t, http.NotFoundHandler())
	hsURL, _ := url.Parse(srv.URL)
	s.client.Client.Client = srv.Client()
	s.client.Client.HomeserverURL = hsURL
	s.client.Client.SpecVersions = &mautrix.RespVersions{
		Versions:         []mautrix.SpecVersion{mautrix.SpecV119},
		UnstableFeatures: map[string]bool{"org.matrix.msc4143.stable": true, "org.matrix.msc4195.stable": true},
	}
	s.serverCaps.DelayedEvents = DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour}
	selfHS := strings.TrimPrefix(srv.URL, "https://")
	self := id.UserID("@carol:" + selfHS)
	const caller = id.UserID("@alice:hsa.example")
	const room = id.RoomID("!call:hsa.example")
	s.client.Client.UserID = self
	s.client.Client.DeviceID = "CAROL"
	s.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[room] = &state.Room{ID: room, Name: "Call"}
	})
	ctx, db := t.Context(), s.client.DB
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", room); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	for _, user := range []id.UserID{self, caller} {
		key := string(user)
		row, err := db.Event.Upsert(ctx, &database.Event{
			RoomID: room, ID: id.EventID("$join-" + key), Sender: user, Type: event.StateMember.Type, StateKey: &key,
			Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CurrentState.Set(ctx, room, event.StateMember, key, row, ""); err != nil {
			t.Fatal(err)
		}
	}
	// The sticky object was set by hsa and kept by this homeserver, without a remaining time.
	raw, err := json.Marshal(rtcwire.Join(rtcwire.ElementSlot, "alice-member", caller, "ALICE", "wss://lk.hsa.example", "hsa.example", false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: "$alice-member", Sender: caller, Type: rtcwire.Unstable.Member,
		Timestamp: jsontime.UM(now.Add(-time.Minute)), Content: raw, Unsigned: []byte("{}"), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	c, err := s.BeginCall(ctx, room)
	if err != nil {
		t.Fatalf("BeginCall: %v", err)
	}
	if c.UsesRoomState() || c.slot.id != rtcwire.ElementSlot {
		t.Fatalf("got roomState=%v slot=%q, want the sticky call in %q", c.UsesRoomState(), c.slot.id, rtcwire.ElementSlot)
	}
	if err := c.sig.sendMember(ctx, room, c.joinContent()); err != nil {
		t.Fatalf("sendMember: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sends) != 1 || !strings.Contains(sends[0].Path, "/send/"+rtcwire.Unstable.Member+"/") || strings.Contains(sends[0].RawQuery, "sticky") {
		t.Fatalf("sends = %v, want one plain %s event", sends, rtcwire.Unstable.Member)
	}
}
