// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/database"
)

type membersServer struct {
	body     atomic.Value // string; empty means fail
	requests atomic.Int32
}

// withMembersServer points the client at a server whose /members answer is
// set by the test. Other requests get an empty object.
func withMembersServer(t *testing.T, h *HiClient) *membersServer {
	t.Helper()
	ms := &membersServer{}
	ms.body.Store("")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(req.URL.Path, "/members") {
			_, _ = w.Write([]byte("{}"))
			return
		}
		ms.requests.Add(1)
		body := ms.body.Load().(string)
		if body == "" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"down"}`))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	var err error
	h.Client, err = mautrix.NewClient(server.URL, "@test:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func membersChunk(events ...string) string {
	return `{"chunk":[` + strings.Join(events, ",") + `]}`
}

func memberEvent(user, id, membership string, ts int) string {
	return `{"type":"m.room.member","room_id":"` + string(sendTestRoom) + `","state_key":"` + user + `","event_id":"` + id +
		`","origin_server_ts":` + strconv.Itoa(ts) + `,"sender":"` + user + `","content":{"membership":"` + membership + `"}}`
}

const meJoined = `{"type":"m.room.member","room_id":"!room:example.org","state_key":"@test:example.org","event_id":"$me","origin_server_ts":1,"sender":"@test:example.org","content":{"membership":"join"}}`

// fullMemberList marks the room as having had its full member list loaded,
// as it is once a session was shared.
func fullMemberList(t *testing.T, h *HiClient, ctx context.Context) {
	t.Helper()
	if err := h.DB.Room.Update(ctx, &database.Room{ID: sendTestRoom, HasMemberList: true}); err != nil {
		t.Fatal(err)
	}
}

func memberListStale(t *testing.T, h *HiClient, ctx context.Context) bool {
	t.Helper()
	stale, err := h.DB.Room.IsMemberListStale(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	return stale
}

func refreshMembers(t *testing.T, h *HiClient, ctx context.Context) {
	t.Helper()
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || room == nil {
		t.Fatalf("room: %v %v", room, err)
	}
	h.refreshMembersBeforeEncrypt(ctx, room)
}

func TestSyncGapMarksMemberListStale(t *testing.T) {
	for _, tc := range []struct {
		name      string
		encrypted bool
		full      bool
		sync      string
		want      bool
	}{
		{"limited encrypted", true, true, `{` + limitedTimeline + `}`, true},
		{"not limited", true, true, `{"timeline":{"events":[{"type":"m.room.message","event_id":"$msg","origin_server_ts":9,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}]}}`, false},
		{"member list never loaded", true, false, `{` + limitedTimeline + `}`, false},
		{"unencrypted", false, true, `{` + limitedTimeline + `}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var h *HiClient
			var ctx context.Context
			if tc.encrypted {
				h, ctx = encryptedRoomWith(t, event.MembershipJoin)
			} else {
				h, ctx, _ = leftClient(t)
				syncJoined(t, h, ctx, `{"state":{"events":[`+bobMember("$bob0", "join", "")+`]}}`)
			}
			if tc.full {
				fullMemberList(t, h, ctx)
			}
			syncJoined(t, h, ctx, tc.sync)
			if got := memberListStale(t, h, ctx); got != tc.want {
				t.Fatalf("member list stale = %v, want %v", got, tc.want)
			}
		})
	}
}

// A leave that lazy loading kept out of the gap only shows up in the fetched
// member list; it must rotate the session and update the stored state.
func TestStaleMemberListRotatesOnHiddenLeave(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored event.Membership
		bob    string
	}{
		{"join became leave", event.MembershipJoin, memberEvent("@bob:x", "$bob1", "leave", 20)},
		{"leave stays leave", event.MembershipLeave, memberEvent("@bob:x", "$bob1", "leave", 20)},
		{"invite stays invite", event.MembershipInvite, memberEvent("@bob:x", "$bob1", "invite", 20)},
		{"join became ban", event.MembershipJoin, memberEvent("@bob:x", "$bob1", "ban", 20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx := encryptedRoomWith(t, tc.stored)
			ms := withMembersServer(t, h)
			fullMemberList(t, h, ctx)
			syncJoined(t, h, ctx, `{`+limitedTimeline+`}`)
			ms.body.Store(membersChunk(meJoined, tc.bob))
			refreshMembers(t, h, ctx)
			if hasOutboundSession(t, h, ctx) {
				t.Fatal("outbound session kept after the refetched list showed a changed non-join membership")
			}
			if got := currentStateID(t, h, ctx, event.StateMember, "@bob:x"); got != "$bob1" {
				t.Fatalf("bob's member event = %q, want $bob1", got)
			}
			if memberListStale(t, h, ctx) {
				t.Fatal("member list still stale after a successful fetch")
			}
			refreshMembers(t, h, ctx)
			if got := ms.requests.Load(); got != 1 {
				t.Fatalf("fetched the member list %d times, want once per gap", got)
			}
		})
	}
}

func TestStaleMemberListKeepsSessionWithoutLeaves(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	ms := withMembersServer(t, h)
	fullMemberList(t, h, ctx)
	// Two gaps before the next send still mean one fetch.
	syncJoined(t, h, ctx, `{`+limitedTimeline+`}`)
	syncJoined(t, h, ctx, `{"timeline":{"limited":true,"prev_batch":"q","events":[{"type":"m.room.message","event_id":"$msg2","origin_server_ts":10,"sender":"@m:x","content":{"msgtype":"m.text","body":"again"}}]}}`)
	ms.body.Store(membersChunk(meJoined,
		memberEvent("@bob:x", "$bob0", "join", 1),
		memberEvent("@carol:x", "$carol", "join", 20),
	))
	refreshMembers(t, h, ctx)
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session dropped though nobody left")
	}
	if got := currentStateID(t, h, ctx, event.StateMember, "@carol:x"); got != "$carol" {
		t.Fatalf("carol's member event = %q, want $carol so she gets the next session", got)
	}
	members, err := h.ClientStore.GetRoomJoinedMembers(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 3 {
		t.Fatalf("joined members = %v, want me, bob and carol", members)
	}
	if got := ms.requests.Load(); got != 1 {
		t.Fatalf("fetched the member list %d times, want 1", got)
	}
}

// Membership that sync already stored after the gap is newer than an older
// answer from /members and stays.
func TestStaleMemberListKeepsNewerSyncState(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	ms := withMembersServer(t, h)
	fullMemberList(t, h, ctx)
	syncJoined(t, h, ctx, `{`+limitedTimeline+`}`)
	syncJoined(t, h, ctx, `{"timeline":{"events":[`+memberEvent("@bob:x", "$bob2", "join", 30)+`]}}`)
	ms.body.Store(membersChunk(meJoined, memberEvent("@bob:x", "$bob1", "leave", 20)))
	refreshMembers(t, h, ctx)
	if got := currentStateID(t, h, ctx, event.StateMember, "@bob:x"); got != "$bob2" {
		t.Fatalf("bob's member event = %q, want the newer $bob2", got)
	}
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session dropped for an older membership")
	}
}

// A failed fetch does not stop the send; the room stays stale and the next
// send tries again.
func TestStaleMemberListRetriesAfterFailure(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	ms := withMembersServer(t, h)
	fullMemberList(t, h, ctx)
	syncJoined(t, h, ctx, `{`+limitedTimeline+`}`)
	refreshMembers(t, h, ctx)
	if !memberListStale(t, h, ctx) {
		t.Fatal("member list no longer stale after a failed fetch")
	}
	if !hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session dropped after a failed fetch")
	}
	ms.body.Store(membersChunk(meJoined, memberEvent("@bob:x", "$bob1", "leave", 20)))
	refreshMembers(t, h, ctx)
	if hasOutboundSession(t, h, ctx) {
		t.Fatal("outbound session kept after the retried fetch showed a leave")
	}
	if memberListStale(t, h, ctx) {
		t.Fatal("member list still stale after the retry")
	}
	if got := ms.requests.Load(); got != 2 {
		t.Fatalf("fetched the member list %d times, want 2", got)
	}
}

// Rooms that never loaded the full list fetch it when the first session is
// shared, so a send does not fetch it again first.
func TestNoRefreshWithoutFullMemberList(t *testing.T) {
	h, ctx := encryptedRoomWith(t, event.MembershipJoin)
	ms := withMembersServer(t, h)
	if err := h.DB.Room.MarkMemberListStale(ctx, sendTestRoom); err != nil {
		t.Fatal(err)
	}
	refreshMembers(t, h, ctx)
	if got := ms.requests.Load(); got != 0 {
		t.Fatalf("fetched the member list %d times, want 0", got)
	}
}
