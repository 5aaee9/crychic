// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/slidingsync"
)

// encryptedRoomWith sets up an encrypted room whose stored state has @bob in
// the given membership, then adds an outbound Megolm session for it.
func encryptedRoomWith(t *testing.T, bobMembership event.Membership) (*HiClient, context.Context) {
	t.Helper()
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{"state":{"events":[
		{"type":"m.room.encryption","state_key":"","event_id":"$enc","origin_server_ts":1,"sender":"@m:x","content":{"algorithm":"m.megolm.v1.aes-sha2"}},
		{"type":"m.room.history_visibility","state_key":"","event_id":"$hv","origin_server_ts":1,"sender":"@m:x","content":{"history_visibility":"shared"}},
		{"type":"m.room.member","state_key":"@test:example.org","event_id":"$me","origin_server_ts":1,"sender":"@test:example.org","content":{"membership":"join"}},
		{"type":"m.room.member","state_key":"@bob:x","event_id":"$bob0","origin_server_ts":1,"sender":"@m:x","content":{"membership":"`+string(bobMembership)+`"}}
	]}}`)
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || room == nil || room.EncryptionEvent == nil {
		t.Fatalf("room not encrypted: %+v %v", room, err)
	}
	ogs, err := crypto.NewOutboundGroupSession(sendTestRoom, room.EncryptionEvent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.CryptoStore.AddOutboundGroupSession(ctx, ogs); err != nil {
		t.Fatal(err)
	}
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session not stored")
	}
	return h, ctx
}

func hasOutboundSession(t *testing.T, h *HiClient, ctx context.Context) bool {
	t.Helper()
	ogs, err := h.CryptoStore.GetOutboundGroupSession(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	return ogs != nil
}

func bobMember(id, membership, prev string) string {
	unsigned := ""
	if prev != "" {
		unsigned = `,"unsigned":{"prev_content":{"membership":"` + prev + `"}}`
	}
	return `{"type":"m.room.member","state_key":"@bob:x","event_id":"` + id + `","origin_server_ts":5,"sender":"@m:x","content":{"membership":"` + membership + `"}` + unsigned + `}`
}

const limitedTimeline = `"timeline":{"limited":true,"prev_batch":"p","events":[
	{"type":"m.room.message","event_id":"$msg","origin_server_ts":9,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}
]}`

// In a limited sync, any membership other than join may hide a join and a
// leave in the omitted events, so the session rotates even when the state
// looks unchanged.
func TestLimitedSyncRotatesOnNonJoinMembership(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored event.Membership
		sync   string
	}{
		{"leave stays leave", event.MembershipLeave,
			`{"state":{"events":[` + bobMember("$bob1", "leave", "leave") + `]},` + limitedTimeline + `}`},
		{"leave without prev_content", event.MembershipLeave,
			`{"state":{"events":[` + bobMember("$bob1", "leave", "") + `]},` + limitedTimeline + `}`},
		{"invite stays invite", event.MembershipInvite,
			`{"state":{"events":[` + bobMember("$bob1", "invite", "invite") + `]},` + limitedTimeline + `}`},
		{"ban stays ban", event.MembershipBan,
			`{"state":{"events":[` + bobMember("$bob1", "ban", "ban") + `]},` + limitedTimeline + `}`},
		{"leave becomes ban", event.MembershipLeave,
			`{"state":{"events":[` + bobMember("$bob1", "ban", "leave") + `]},` + limitedTimeline + `}`},
		{"knock", event.MembershipLeave,
			`{"state":{"events":[` + bobMember("$bob1", "knock", "") + `]},` + limitedTimeline + `}`},
		{"timeline leave after gap", event.MembershipLeave,
			`{"timeline":{"limited":true,"prev_batch":"p","events":[` + bobMember("$bob1", "leave", "leave") + `]}}`},
		{"state_after leave", event.MembershipLeave,
			`{"state_after":{"events":[` + bobMember("$bob1", "leave", "") + `]},` + limitedTimeline + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx := encryptedRoomWith(t, tc.stored)
			syncJoined(t, h, ctx, tc.sync)
			if hasOutboundSession(t, h, ctx) {
				t.Fatal("outbound session kept after a non-join membership in a limited sync")
			}
		})
	}
}

func TestLimitedSyncKeepsSessionForJoin(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	syncJoined(t, h, ctx, `{"state":{"events":[`+bobMember("$bob1", "join", "join")+`]},`+limitedTimeline+`}`)
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session dropped for a member who is still joined")
	}
	if got := currentStateID(t, h, ctx, event.StateMember, "@bob:x"); got != "$bob1" {
		t.Fatalf("bob's member event = %q, want $bob1", got)
	}
}

// Without a gap, a membership that matches the previous one changes nothing,
// so the session stays.
func TestUnlimitedSyncKeepsSessionForSameMembership(t *testing.T) {
	for _, m := range []event.Membership{event.MembershipLeave, event.MembershipInvite, event.MembershipBan} {
		t.Run(string(m), func(t *testing.T) {
			h, ctx := encryptedRoomWith(t, m)
			syncJoined(t, h, ctx, `{"timeline":{"events":[`+bobMember("$bob1", string(m), string(m))+`]}}`)
			if !hasOutboundSession(t, h, ctx) {
				t.Fatal("outbound session dropped without a gap or a membership change")
			}
		})
	}
}

func TestUnlimitedSyncStillRotatesOnLeave(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	syncJoined(t, h, ctx, `{"timeline":{"events":[`+bobMember("$bob1", "leave", "join")+`]}}`)
	if hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session kept after a member left")
	}
}

func TestUnencryptedLimitedSyncHasNoSession(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, `{"state":{"events":[`+bobMember("$bob0", "leave", "")+`]}}`)
	syncJoined(t, h, ctx, `{"state":{"events":[`+bobMember("$bob1", "leave", "leave")+`]},`+limitedTimeline+`}`)
	if got := currentStateID(t, h, ctx, event.StateMember, "@bob:x"); got != "$bob1" {
		t.Fatalf("bob's member event = %q, want $bob1", got)
	}
}

// Sliding sync reports a gap with limited and sends required_state as state
// after the timeline; the same rule applies once it is converted.
func TestSlidingSyncLimitedRotatesOnNonJoinMembership(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limited bool
		want    bool
	}{
		{"limited", true, false},
		{"not limited", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx := encryptedRoomWith(t, event.MembershipLeave)
			var resp slidingsync.Response
			raw := `{"pos":"1","rooms":{"` + string(sendTestRoom) + `":{
				"membership":"join",
				"limited":` + map[bool]string{true: "true", false: "false"}[tc.limited] + `,
				"prev_batch":"p",
				"required_state":[` + bobMember("$bob1", "leave", "leave") + `],
				"timeline":[{"type":"m.room.message","event_id":"$msg","origin_server_ts":9,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}]
			}}}`
			if err := json.Unmarshal([]byte(raw), &resp); err != nil {
				t.Fatal(err)
			}
			out, _ := slidingsync.ToRespSync(&resp, "1")
			joined := out.Rooms.Join[sendTestRoom]
			if joined == nil {
				t.Fatal("room not converted as joined")
			}
			if joined.Timeline.Limited != tc.limited {
				t.Fatalf("converted limited = %v, want %v", joined.Timeline.Limited, tc.limited)
			}
			if err := h.processSyncJoinedRoom(ctx, sendTestRoom, joined, nil); err != nil {
				t.Fatal(err)
			}
			if got := hasOutboundSession(t, h, ctx); got != tc.want {
				t.Fatalf("outbound session kept = %v, want %v", got, tc.want)
			}
		})
	}
}
