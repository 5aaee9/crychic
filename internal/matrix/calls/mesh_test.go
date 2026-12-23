// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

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

	"errors"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"
)

type beginCallMeshFixture struct {
	withSFU    bool
	withTurn   bool
	isDM       bool
	peerHasSFU bool
	peerNoMesh bool
	route      CallRoute
	prefs      config.DirectCallPrefs
}

func runBeginCallMeshFixture(t *testing.T, f beginCallMeshFixture) (*CallSession, error) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			io.WriteString(w, `{"chunk":[],"start":"s"}`)
		case strings.HasSuffix(r.URL.Path, "/voip/turnServer") && f.withTurn:
			io.WriteString(w, `{"uris":["turns:turn.example:5349"],"username":"u","password":"p","ttl":600}`)
		case strings.HasSuffix(r.URL.Path, "/rtc/transports") && f.withSFU:
			io.WriteString(w, `{"rtc_transports":[{"type":"livekit","url":"wss://sfu.example"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s, host := newTestCalls(t)
	prefs := config.NewAccountPrefsStore(nil, "", config.AccountPreferences{DirectCalls: f.prefs})
	s.prefs = func() *config.AccountPrefsStore { return prefs }
	hsURL, _ := url.Parse(srv.URL)
	s.client().Client.Client = srv.Client()
	s.client().Client.HomeserverURL = hsURL
	s.client().Client.SpecVersions = &mautrix.RespVersions{
		Versions:         []mautrix.SpecVersion{mautrix.SpecV119},
		UnstableFeatures: map[string]bool{"org.matrix.msc4143.stable": true, "org.matrix.msc4195.stable": true, "org.matrix.msc4354": true},
	}
	host.delayed = delayed.Support{API: delayed.Stable, MaxDelay: time.Hour}
	self := id.UserID("@carol:" + strings.TrimPrefix(srv.URL, "https://"))
	const caller = id.UserID("@alice:hsa.example")
	const room = id.RoomID("!call:hsa.example")
	s.client().Client.UserID = self
	s.client().Client.DeviceID = "CAROL"
	dmUser := id.UserID("")
	if f.isDM {
		dmUser = caller
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[room] = &state.Room{ID: room, Name: "Call", DMUserID: dmUser}
	})
	ctx, db := t.Context(), s.client().DB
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
	slotKey := rtcwire.ElementSlot
	slotRow, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: "$slot", Sender: caller, Type: rtcwire.Stable.Slot, StateKey: &slotKey,
		Timestamp: jsontime.UM(now), Content: []byte(`{"status":"open","application":{"type":"m.call"}}`), Unsigned: []byte("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CurrentState.Set(ctx, room, event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, slotKey, slotRow, ""); err != nil {
		t.Fatal(err)
	}
	peerSFUURL := ""
	if f.peerHasSFU {
		peerSFUURL = "wss://sfu.example"
	}
	raw, err := json.Marshal(rtcwire.Join(rtcwire.ElementSlot, "alice-member", "ALICE", peerSFUURL, "", !f.peerNoMesh))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: "$alice-member", Sender: caller, Type: rtcwire.Unstable.Member,
		Timestamp: jsontime.UM(now.Add(-time.Minute)), Content: raw, Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	return s.BeginCallWithRoute(ctx, room, f.route)
}

// Without any call server, a sticky direct chat call joins over full mesh under default settings.
func TestBeginCallJoinsOverFullMeshWithoutCallServer(t *testing.T) {
	t.Parallel()
	c, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true})
	if err != nil {
		t.Fatalf("BeginCall: %v", err)
	}
	if c.slot.id != rtcwire.ElementSlot || !c.FullMesh || c.FullMeshRelayOnly || c.HasSFU() {
		t.Fatalf("got slot=%q mesh=%v relay=%v sfu=%+v, want a full mesh only call",
			c.slot.id, c.FullMesh, c.FullMeshRelayOnly, c.SFU)
	}
	content := c.joinContent()
	if _, ok := content.LiveKitTransport(); ok {
		t.Fatalf("published a call server: %+v", content.Transports)
	}
	if d, ok := content.FullMeshDevice(); !ok || d != "CAROL" {
		t.Fatalf("full mesh device = %q, %v", d, ok)
	}
}

func TestBeginCallDirectCallPolicies(t *testing.T) {
	t.Parallel()
	// Group room with default policy (direct chats only) refuses full mesh fallback.
	if _, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: false}); !errors.Is(err, ErrDirectCallsDisabled) {
		t.Fatalf("group default: err = %v, want ErrDirectCallsDisabled", err)
	}
	// Policy off refuses even in direct chats.
	if _, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, prefs: config.DirectCallPrefs{Policy: config.DirectCallOff}}); !errors.Is(err, ErrDirectCallsDisabled) {
		t.Fatalf("dm off: err = %v, want ErrDirectCallsDisabled", err)
	}
	// Policy all allows full mesh in group rooms.
	if c, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: false, prefs: config.DirectCallPrefs{Policy: config.DirectCallAllRooms}}); err != nil || !c.FullMesh {
		t.Fatalf("group all: c=%+v err=%v", c, err)
	}
	// Relay-only without TURN refuses instead of falling back to direct ICE.
	if _, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, prefs: config.DirectCallPrefs{RelayOnly: true}}); !errors.Is(err, ErrDirectCallRelayUnavailable) {
		t.Fatalf("relay without turn: err = %v, want ErrDirectCallRelayUnavailable", err)
	}
	// Relay-only with TURN prefetches credentials and marks session relay-only.
	c, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withTurn: true, prefs: config.DirectCallPrefs{RelayOnly: true}})
	if err != nil || !c.FullMesh || !c.FullMeshRelayOnly || c.InitialTurn == nil || len(c.InitialTurn.URIs) == 0 {
		t.Fatalf("relay with turn: c=%+v err=%v", c, err)
	}
	// In a DM where the peer publishes only full mesh, join over full mesh without dialing local SFU.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true})
	if err != nil || c.HasSFU() || !c.FullMesh {
		t.Fatalf("dm peer mesh-only with local sfu: c=%+v err=%v", c, err)
	}
	// With SFU available and peer also on SFU, default AllowAlongside=false keeps full mesh off.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, peerHasSFU: true})
	if err != nil || !c.HasSFU() || c.FullMesh || c.joinContent().CanSubscribeFullMesh() {
		t.Fatalf("sfu default: c=%+v err=%v", c, err)
	}
	// With SFU and AllowAlongside=true, full mesh is published alongside SFU.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, peerHasSFU: true, prefs: config.DirectCallPrefs{AllowAlongside: true}})
	if err != nil || !c.HasSFU() || !c.FullMesh {
		t.Fatalf("sfu alongside: c=%+v err=%v", c, err)
	}
	// With SFU, AllowAlongside=true, and RelayOnly=true but no TURN, skips full mesh without failing SFU.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, peerHasSFU: true, prefs: config.DirectCallPrefs{AllowAlongside: true, RelayOnly: true}})
	if err != nil || !c.HasSFU() || c.FullMesh {
		t.Fatalf("sfu alongside relay no turn: c=%+v err=%v", c, err)
	}
	// PreferDirect skips SFU when no peer is SFU-only.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, peerHasSFU: true, prefs: config.DirectCallPrefs{PreferDirect: true}})
	if err != nil || c.HasSFU() || !c.FullMesh {
		t.Fatalf("prefer direct: c=%+v err=%v", c, err)
	}
	// PreferDirect falls back to SFU (alongside full mesh) when an existing peer is SFU-only.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, peerHasSFU: true, peerNoMesh: true, prefs: config.DirectCallPrefs{PreferDirect: true}})
	if err != nil || !c.HasSFU() || !c.FullMesh {
		t.Fatalf("prefer direct with sfu-only peer: c=%+v err=%v", c, err)
	}
	// Explicit CallRouteDirect overrides group policy and skips SFU.
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: false, withSFU: true, peerHasSFU: true, route: CallRouteDirect, prefs: config.DirectCallPrefs{Policy: config.DirectCallOff}})
	if err != nil || c.HasSFU() || !c.FullMesh || c.FullMeshRelayOnly {
		t.Fatalf("route direct override: c=%+v err=%v", c, err)
	}
	// Explicit CallRouteRelayed requires TURN even when RelayOnly is off in prefs.
	if _, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, route: CallRouteRelayed}); !errors.Is(err, ErrDirectCallRelayUnavailable) {
		t.Fatalf("route relayed without turn: err = %v, want ErrDirectCallRelayUnavailable", err)
	}
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, withTurn: true, route: CallRouteRelayed})
	if err != nil || c.HasSFU() || !c.FullMesh || !c.FullMeshRelayOnly {
		t.Fatalf("route relayed with turn: c=%+v err=%v", c, err)
	}
	// Explicit CallRouteServer forces SFU only and fails with ErrNoRTCTransport when no SFU exists.
	if _, err := runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, route: CallRouteServer}); !errors.Is(err, ErrNoRTCTransport) {
		t.Fatalf("route server without sfu: err = %v, want ErrNoRTCTransport", err)
	}
	c, err = runBeginCallMeshFixture(t, beginCallMeshFixture{isDM: true, withSFU: true, route: CallRouteServer, prefs: config.DirectCallPrefs{PreferDirect: true, AllowAlongside: true}})
	if err != nil || !c.HasSFU() || c.FullMesh {
		t.Fatalf("route server with sfu: c=%+v err=%v", c, err)
	}
}

func meshTestCalls(t *testing.T) (*Calls, *CallSession) {
	t.Helper()
	s, _ := newTestCalls(t)
	c := &CallSession{RoomID: "!room:x", MemberID: "me", UserID: "@me:x", DeviceID: "ME", FullMesh: true, slot: callSlotState{id: rtcwire.ElementSlot, eventType: rtcwire.Unstable.Member, exists: true, open: true}}
	s.call = c
	return s, c
}

func meshMessage(c *CallSession, from string) rtcwire.MeshMessage {
	return rtcwire.MeshMessage{RoomID: c.RoomID, SlotID: c.slot.id, MemberID: from, ClaimedDeviceID: "BOB", TargetMemberID: c.MemberID, ConnectionID: "conn"}
}

func TestAcceptMeshChecksSession(t *testing.T) {
	t.Parallel()
	s, c := meshTestCalls(t)
	ctx := t.Context()
	raw, _ := json.Marshal(rtcwire.Join(c.slot.id, "bob-member", "BOB", "", "", true))
	var bob rtcwire.Membership
	if err := json.Unmarshal(raw, &bob); err != nil {
		t.Fatal(err)
	}
	s.rtc.set(c.RoomID, []rtcMember{{Event: sticky.Event{RoomID: c.RoomID, Sender: "@bob:x"}, Content: bob}})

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

	c.FullMesh = false
	p := pendingMesh{sender: "@bob:x", kind: rtcwire.MeshSubscribe, msg: meshMessage(c, "bob-member")}
	if _, reason := s.acceptMesh(ctx, p, false); reason != "not_in_session" {
		t.Fatalf("with full mesh off: %q", reason)
	}
	s.call = nil
	if _, reason := s.acceptMesh(ctx, p, false); reason != "not_in_session" {
		t.Fatalf("without a call: %q", reason)
	}
}

func TestMeshSignalsMustBeEncrypted(t *testing.T) {
	t.Parallel()
	s, c := meshTestCalls(t)
	var got []MeshSignal
	s.SetMeshHandler(func(sig MeshSignal) { got = append(got, sig) })
	msg := meshMessage(c, "ghost")
	content, _ := json.Marshal(msg)
	td := &jsoncmd.SyncToDevice{Sender: "@bob:x", Type: event.Type{Type: rtcwire.MeshSubscribe.Type(), Class: event.ToDeviceEventType}, Content: content}
	s.HandleMesh(t.Context(), td, rtcwire.MeshSubscribe)
	if len(s.mesh.pending) != 0 || len(got) != 0 {
		t.Fatal("accepted a cleartext signal")
	}
	td.Encrypted, td.SenderKey = true, "key"
	s.HandleMesh(t.Context(), td, rtcwire.MeshSubscribe)
	if len(s.mesh.pending) != 1 {
		t.Fatalf("held %d subscribes from an unknown member, want 1", len(s.mesh.pending))
	}
	// Only a subscribe may arrive before its sender's membership.
	td.Type.Type = rtcwire.MeshClose.Type()
	s.HandleMesh(t.Context(), td, rtcwire.MeshClose)
	if len(s.mesh.pending) != 1 || len(got) != 0 {
		t.Fatal("held a close from an unknown member")
	}
}

func TestHeldMeshSubscribes(t *testing.T) {
	t.Parallel()
	s, c := meshTestCalls(t)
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
