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
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

// Without any call server, a sticky call is joined over full mesh alone.
func TestBeginCallJoinsOverFullMeshWithoutCallServer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			io.WriteString(w, `{"chunk":[],"start":"s"}`)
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
	self := id.UserID("@carol:" + strings.TrimPrefix(srv.URL, "https://"))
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
	// The caller publishes only over full mesh.
	raw, err := json.Marshal(rtcwire.Join(rtcwire.ElementSlot, "alice-member", caller, "ALICE", "", "", true))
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
	if c.UsesRoomState() || c.slot.id != rtcwire.ElementSlot || !c.FullMesh || c.HasSFU() {
		t.Fatalf("got roomState=%v slot=%q mesh=%v sfu=%+v, want a full mesh only sticky call", c.UsesRoomState(), c.slot.id, c.FullMesh, c.SFU)
	}
	content := c.joinContent()
	if _, ok := content.LiveKitTransport(); ok {
		t.Fatalf("published a call server: %+v", content.Transports)
	}
	if d, ok := content.FullMeshDevice(); !ok || d != "CAROL" {
		t.Fatalf("full mesh device = %q, %v", d, ok)
	}
}

func meshTestService(t *testing.T) (*Service, *CallSession) {
	t.Helper()
	s := newHicliTestService(t, http.NotFoundHandler())
	c := &CallSession{RoomID: "!room:x", MemberID: "me", UserID: "@me:x", DeviceID: "ME", slot: callSlotState{id: rtcwire.ElementSlot, eventType: rtcwire.Unstable.Member, exists: true, open: true}}
	s.call = c
	return s, c
}

func meshMessage(c *CallSession, from string) rtcwire.MeshMessage {
	return rtcwire.MeshMessage{RoomID: c.RoomID, SlotID: c.slot.id, MemberID: from, ClaimedDeviceID: "BOB", TargetMemberID: c.MemberID, ConnectionID: "conn"}
}

func TestAcceptMeshChecksSession(t *testing.T) {
	s, c := meshTestService(t)
	ctx := t.Context()
	raw, _ := json.Marshal(rtcwire.Join(c.slot.id, "bob-member", "@bob:x", "BOB", "", "", true))
	var bob rtcwire.Membership
	if err := json.Unmarshal(raw, &bob); err != nil {
		t.Fatal(err)
	}
	s.rtc.set(c.RoomID, []rtcMember{{Event: StickyEvent{RoomID: c.RoomID, Sender: "@bob:x"}, Content: bob}})

	for name, tc := range map[string]struct {
		edit   func(*pendingMesh)
		reason string
	}{
		"other room":     {func(p *pendingMesh) { p.msg.RoomID = "!other:x" }, "not_in_session"},
		"other slot":     {func(p *pendingMesh) { p.msg.SlotID = "other" }, "not_in_session"},
		"other target":   {func(p *pendingMesh) { p.msg.TargetMemberID = "someone" }, "not_in_session"},
		"unknown member": {func(p *pendingMesh) { p.msg.MemberID = "ghost" }, "no_member"},
		"wrong sender":   {func(p *pendingMesh) { p.sender = "@eve:x" }, "sender_mismatch"},
		// Bob's device keys were never fetched.
		"unknown device": {func(*pendingMesh) {}, "unknown_device"},
	} {
		p := pendingMesh{sender: "@bob:x", senderKey: "key", kind: rtcwire.MeshSubscribe, msg: meshMessage(c, "bob-member"), at: time.Now()}
		tc.edit(&p)
		if _, reason := s.acceptMesh(ctx, p, false); reason != tc.reason {
			t.Errorf("%s: reason %q, want %q", name, reason, tc.reason)
		}
	}

	s.call = nil
	p := pendingMesh{sender: "@bob:x", kind: rtcwire.MeshSubscribe, msg: meshMessage(c, "bob-member")}
	if _, reason := s.acceptMesh(ctx, p, false); reason != "not_in_session" {
		t.Fatalf("without a call: %q", reason)
	}
}

func TestMeshSignalsMustBeEncrypted(t *testing.T) {
	s, c := meshTestService(t)
	var got []MeshSignal
	s.SetMeshHandler(func(sig MeshSignal) { got = append(got, sig) })
	msg := meshMessage(c, "ghost")
	content, _ := json.Marshal(msg)
	td := &jsoncmd.SyncToDevice{Sender: "@bob:x", Type: event.Type{Type: rtcwire.MeshSubscribe.Type(), Class: event.ToDeviceEventType}, Content: content}
	s.handleMeshSignal(t.Context(), td, rtcwire.MeshSubscribe)
	if len(s.mesh.pending) != 0 || len(got) != 0 {
		t.Fatal("accepted a cleartext signal")
	}
	td.Encrypted, td.SenderKey = true, "key"
	s.handleMeshSignal(t.Context(), td, rtcwire.MeshSubscribe)
	if len(s.mesh.pending) != 1 {
		t.Fatalf("held %d subscribes from an unknown member, want 1", len(s.mesh.pending))
	}
	// Only a subscribe may arrive before its sender's membership.
	td.Type.Type = rtcwire.MeshClose.Type()
	s.handleMeshSignal(t.Context(), td, rtcwire.MeshClose)
	if len(s.mesh.pending) != 1 || len(got) != 0 {
		t.Fatal("held a close from an unknown member")
	}
}

func TestHeldMeshSubscribes(t *testing.T) {
	s, c := meshTestService(t)
	start := time.Now()
	for i := range meshPendingMax + 5 {
		s.holdMesh(pendingMesh{kind: rtcwire.MeshSubscribe, msg: meshMessage(c, "ghost"), at: start.Add(time.Duration(i) * time.Millisecond)})
	}
	if len(s.mesh.pending) != meshPendingMax {
		t.Fatalf("held %d, want %d", len(s.mesh.pending), meshPendingMax)
	}
	s.holdMesh(pendingMesh{kind: rtcwire.MeshSubscribe, msg: meshMessage(c, "ghost"), at: start.Add(meshSubscribeGrace + time.Second)})
	if len(s.mesh.pending) != 1 {
		t.Fatalf("kept %d expired subscribes", len(s.mesh.pending)-1)
	}
	// A retry for another room leaves it held; one for its room takes it out,
	// and the member being still unknown holds it again.
	s.mesh.pending[0].at = time.Now()
	s.retryHeldMesh(t.Context(), "!other:x")
	if len(s.mesh.pending) != 1 {
		t.Fatal("retried a subscribe for another room")
	}
	s.retryHeldMesh(t.Context(), c.RoomID)
	if len(s.mesh.pending) != 1 {
		t.Fatalf("held %d after retry, want 1", len(s.mesh.pending))
	}
	s.SetMeshHandler(nil)
	if len(s.mesh.pending) != 0 {
		t.Fatal("a new handler kept old subscribes")
	}
}
