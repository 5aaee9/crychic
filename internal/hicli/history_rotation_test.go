// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/slidingsync"
)

func historyStateEvent(eventID, visibility string, ts int) string {
	return fmt.Sprintf(`{"type":"m.room.history_visibility","state_key":"","event_id":%q,"origin_server_ts":%d,"sender":"@m:x","content":{"history_visibility":%q}}`, eventID, ts, visibility)
}

// encryptedHistoryClient returns a client whose test room is encrypted with
// the given history visibility, and whose crypto machine is loaded.
func encryptedHistoryClient(t *testing.T, visibility string) (*HiClient, context.Context) {
	t.Helper()
	h, ctx, _ := leftClient(t)
	// The test server swaps the client after the machine was made; point the
	// machine at it so sharing a session reaches the stub server.
	h.Crypto.Client = h.Client
	if err := h.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	syncJoined(t, h, ctx, `{"state":{"events":[
		{"type":"m.room.encryption","state_key":"","event_id":"$enc","origin_server_ts":1,"sender":"@m:x","content":{"algorithm":"m.megolm.v1.aes-sha2"}},
		`+historyStateEvent("$hv0", visibility, 1)+`
	]}}`)
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || room == nil || room.EncryptionEvent == nil {
		t.Fatalf("room not encrypted: %+v %v", room, err)
	}
	return h, ctx
}

// shareSession makes the room's outbound session the way sending a message
// does, and returns it.
func shareSession(t *testing.T, h *HiClient, ctx context.Context) *crypto.OutboundGroupSession {
	t.Helper()
	if err := h.Crypto.ShareGroupSession(ctx, sendTestRoom, nil); err != nil {
		t.Fatal(err)
	}
	return outboundSession(t, h, ctx)
}

func outboundSession(t *testing.T, h *HiClient, ctx context.Context) *crypto.OutboundGroupSession {
	t.Helper()
	session, err := h.CryptoStore.GetOutboundGroupSession(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// putSession stores an outbound session with the given shared_history flag,
// nil meaning a session made before the flag was recorded.
func putSession(t *testing.T, h *HiClient, ctx context.Context, shared *bool) *crypto.OutboundGroupSession {
	t.Helper()
	session, err := crypto.NewOutboundGroupSession(sendTestRoom, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	session.SharedHistory = shared
	session.Shared = true
	if err = h.CryptoStore.AddOutboundGroupSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	return session
}

func sessionID(s *crypto.OutboundGroupSession) id.SessionID {
	if s == nil {
		return ""
	}
	return s.ID()
}

func TestHistoryVisibilityRotatesSession(t *testing.T) {
	for _, tc := range []struct {
		name   string
		start  string
		sync   string
		rotate bool
	}{
		{"shared to joined in timeline", "shared", `{"timeline":{"events":[` + historyStateEvent("$hv1", "joined", 2) + `]}}`, true},
		{"shared to invited in timeline", "shared", `{"timeline":{"events":[` + historyStateEvent("$hv1", "invited", 2) + `]}}`, true},
		{"joined to shared in timeline", "joined", `{"timeline":{"events":[` + historyStateEvent("$hv1", "shared", 2) + `]}}`, true},
		{"joined to world_readable in timeline", "joined", `{"timeline":{"events":[` + historyStateEvent("$hv1", "world_readable", 2) + `]}}`, true},
		// A gappy sync carries the change only in the state block.
		{"change in state block of limited sync", "shared", `{"state":{"events":[` + historyStateEvent("$hv1", "joined", 2) + `]},"timeline":{"limited":true,"prev_batch":"pb","events":[]}}`, true},
		{"change only in state_after", "shared", `{"state_after":{"events":[` + historyStateEvent("$hv1", "joined", 2) + `]}}`, true},
		// The flip happened, so keys may already have gone out under the old
		// setting, even though state_after shows it changed back.
		{"flip and back with state_after", "shared", `{"timeline":{"events":[` + historyStateEvent("$hv1", "joined", 2) + `,` + historyStateEvent("$hv2", "shared", 3) + `]},"state_after":{"events":[` + historyStateEvent("$hv2", "shared", 3) + `]}}`, true},
		{"same flag, other value", "shared", `{"timeline":{"events":[` + historyStateEvent("$hv1", "world_readable", 2) + `]}}`, false},
		{"joined to invited keeps flag", "joined", `{"timeline":{"events":[` + historyStateEvent("$hv1", "invited", 2) + `]}}`, false},
		{"same event resent", "shared", `{"state":{"events":[` + historyStateEvent("$hv0", "shared", 1) + `]}}`, false},
		{"unrelated state", "shared", `{"timeline":{"events":[{"type":"m.room.name","state_key":"","event_id":"$n","origin_server_ts":2,"sender":"@m:x","content":{"name":"n"}}]}}`, false},
		{"wrong state key", "shared", `{"timeline":{"events":[{"type":"m.room.history_visibility","state_key":"x","event_id":"$hv1","origin_server_ts":2,"sender":"@m:x","content":{"history_visibility":"joined"}}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx := encryptedHistoryClient(t, tc.start)
			before := shareSession(t, h, ctx)
			if before.SharedHistory == nil || *before.SharedHistory != event.HistoryVisibility(tc.start).SharedHistory() {
				t.Fatalf("new session flag = %v for %s", before.SharedHistory, tc.start)
			}
			syncJoined(t, h, ctx, tc.sync)
			if got := outboundSession(t, h, ctx); (got == nil) != tc.rotate {
				t.Fatalf("session after sync = %v, want rotated %v", sessionID(got), tc.rotate)
			}
			after := shareSession(t, h, ctx)
			if reused := after.ID() == before.ID(); reused == tc.rotate {
				t.Fatalf("next send reused session: %v, want %v", reused, !tc.rotate)
			}
			current, err := h.ClientStore.GetHistoryVisibility(ctx, sendTestRoom)
			if err != nil {
				t.Fatal(err)
			}
			if after.SharedHistory == nil || *after.SharedHistory != current.SharedHistory() {
				t.Fatalf("session flag %v, room history visibility %q", after.SharedHistory, current.HistoryVisibility)
			}
		})
	}
}

func TestHistoryVisibilityUnflaggedSession(t *testing.T) {
	h, ctx := encryptedHistoryClient(t, "shared")
	old := putSession(t, h, ctx, nil)
	syncJoined(t, h, ctx, `{"timeline":{"events":[`+historyStateEvent("$hv1", "shared", 2)+`]}}`)
	if got := outboundSession(t, h, ctx); got != nil {
		t.Fatalf("session %s without shared_history flag kept", old.ID())
	}
	flagged := putSession(t, h, ctx, new(true))
	syncJoined(t, h, ctx, `{"timeline":{"events":[`+historyStateEvent("$hv2", "world_readable", 3)+`]}}`)
	if got := outboundSession(t, h, ctx); sessionID(got) != flagged.ID() {
		t.Fatalf("flagged session replaced by %v", sessionID(got))
	}
}

func TestHistoryVisibilityUnencryptedRoom(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{"state":{"events":[`+historyStateEvent("$hv0", "shared", 1)+`]}}`)
	// A leftover session must not be touched while the room is not known to
	// be encrypted, matching how memberships are handled.
	old := putSession(t, h, ctx, new(true))
	syncJoined(t, h, ctx, `{"timeline":{"events":[`+historyStateEvent("$hv1", "joined", 2)+`]}}`)
	if got := outboundSession(t, h, ctx); sessionID(got) != old.ID() {
		t.Fatalf("session in unencrypted room changed to %v", sessionID(got))
	}
}

func TestHistoryVisibilitySoftFailed(t *testing.T) {
	h, ctx := encryptedHistoryClient(t, "shared")
	old := shareSession(t, h, ctx)
	syncJoined(t, h, ctx, `{"timeline":{"events":[{"type":"m.room.history_visibility","state_key":"","event_id":"$hv1","origin_server_ts":2,"sender":"@m:x","content":{"history_visibility":"joined"},"unsigned":{"io.element.synapse.soft_failed":true}}]}}`)
	if got := outboundSession(t, h, ctx); sessionID(got) != old.ID() {
		t.Fatalf("soft-failed event rotated session to %v", sessionID(got))
	}
}

// processSlidingRoom runs one sliding sync room result through the same path
// as runSlidingSync.
func processSlidingRoom(t *testing.T, h *HiClient, ctx context.Context, raw string) {
	t.Helper()
	var room slidingsync.RoomResult
	if err := json.Unmarshal([]byte(raw), &room); err != nil {
		t.Fatal(err)
	}
	resp := &slidingsync.Response{Pos: "p", Rooms: map[id.RoomID]*slidingsync.RoomResult{sendTestRoom: &room}}
	v3Resp, _ := slidingsync.ToRespSync(resp, "v3")
	meta := &slidingSyncMeta{
		Cursors:    slidingsync.Cursors{Pos: resp.Pos},
		Membership: map[id.RoomID]event.Membership{sendTestRoom: event.MembershipJoin},
	}
	if err := h.syncer.processResponse(ctx, v3Resp, "", meta); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryVisibilityRotatesSessionSlidingSync(t *testing.T) {
	for _, tc := range []struct {
		name   string
		room   string
		rotate bool
	}{
		{"required_state change", `{"membership":"join","required_state":[` + historyStateEvent("$hv1", "joined", 2) + `]}`, true},
		{"timeline change", `{"membership":"join","timeline":[` + historyStateEvent("$hv1", "joined", 2) + `],"required_state":[` + historyStateEvent("$hv1", "joined", 2) + `]}`, true},
		{"timeline flip and back", `{"membership":"join","timeline":[` + historyStateEvent("$hv1", "invited", 2) + `,` + historyStateEvent("$hv2", "world_readable", 3) + `],"required_state":[` + historyStateEvent("$hv2", "world_readable", 3) + `]}`, true},
		{"limited with change", `{"membership":"join","limited":true,"prev_batch":"pb","required_state":[` + historyStateEvent("$hv1", "invited", 2) + `]}`, true},
		{"same state resent", `{"membership":"join","required_state":[` + historyStateEvent("$hv0", "shared", 1) + `]}`, false},
		{"same flag", `{"membership":"join","required_state":[` + historyStateEvent("$hv1", "world_readable", 2) + `]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx := encryptedHistoryClient(t, "shared")
			before := shareSession(t, h, ctx)
			processSlidingRoom(t, h, ctx, tc.room)
			if got := outboundSession(t, h, ctx); (got == nil) != tc.rotate {
				t.Fatalf("session after sliding sync = %v, want rotated %v", sessionID(got), tc.rotate)
			}
			after := shareSession(t, h, ctx)
			if reused := after.ID() == before.ID(); reused == tc.rotate {
				t.Fatalf("next send reused session: %v, want %v", reused, !tc.rotate)
			}
		})
	}
}
