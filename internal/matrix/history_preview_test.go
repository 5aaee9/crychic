// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func newHistoryPreviewService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{roomState: testRoomState(nil), client: &hicli.HiClient{Client: cli, Account: &database.Account{UserID: "@me:example.org"}}}
}

const historyPreviewPage = `{
	"start": "t10",
	"end": "t5",
	"chunk": [
		{"type": "m.room.message", "event_id": "$edit", "sender": "@alice:example.org", "origin_server_ts": 6000,
		 "content": {"msgtype": "m.text", "body": "* hello there", "m.new_content": {"msgtype": "m.text", "body": "hello there"},
		             "m.relates_to": {"rel_type": "m.replace", "event_id": "$hello"}}},
		{"type": "m.room.message", "event_id": "$fake_edit", "sender": "@mallory:example.org", "origin_server_ts": 5500,
		 "content": {"msgtype": "m.text", "body": "* pwned", "m.new_content": {"msgtype": "m.text", "body": "pwned"},
		             "m.relates_to": {"rel_type": "m.replace", "event_id": "$hello"}}},
		{"type": "m.room.message", "event_id": "$thread", "sender": "@bob:example.org", "origin_server_ts": 5000,
		 "content": {"msgtype": "m.text", "body": "in a thread", "m.relates_to": {"rel_type": "m.thread", "event_id": "$hello"}}},
		{"type": "m.room.encrypted", "event_id": "$secret", "sender": "@bob:example.org", "origin_server_ts": 4000,
		 "content": {"algorithm": "m.megolm.v1.aes-sha2", "ciphertext": "AAAA", "session_id": "s", "sender_key": "k", "device_id": "D"}},
		{"type": "m.room.message", "event_id": "$reply", "sender": "@bob:example.org", "origin_server_ts": 3000,
		 "content": {"msgtype": "m.text", "body": "hi Alice", "m.relates_to": {"m.in_reply_to": {"event_id": "$hello"}}}},
		{"type": "m.room.message", "event_id": "$hello", "sender": "@alice:example.org", "origin_server_ts": 2000,
		 "content": {"msgtype": "m.text", "body": "hello"}},
		{"type": "m.room.member", "event_id": "$bobjoin", "sender": "@bob:example.org", "state_key": "@bob:example.org", "origin_server_ts": 1000,
		 "content": {"membership": "join", "displayname": "Bob"}}
	],
	"state": [
		{"type": "m.room.member", "event_id": "$alice", "sender": "@alice:example.org", "state_key": "@alice:example.org", "origin_server_ts": 1,
		 "content": {"membership": "join", "displayname": "Alice", "avatar_url": "mxc://example.org/alice"}}
	]
}`

func TestPreviewRoomHistoryReadsWithoutJoining(t *testing.T) {
	t.Parallel()
	var gotPath string
	var gotQuery url.Values
	requests := 0
	svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		gotPath = r.URL.EscapedPath()
		gotQuery = r.URL.Query()
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = io.WriteString(w, historyPreviewPage)
	})

	page, err := svc.PreviewRoomHistory(context.Background(), "!room:example.org", "older")
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 || !strings.HasSuffix(gotPath, "/rooms/%21room:example.org/messages") {
		t.Fatalf("requests=%d path=%q, want one /messages request", requests, gotPath)
	}
	if gotQuery.Get("dir") != "b" || gotQuery.Get("from") != "older" || gotQuery.Get("limit") != "30" {
		t.Fatalf("query = %v", gotQuery)
	}
	var filter mautrix.FilterPart
	if err := json.Unmarshal([]byte(gotQuery.Get("filter")), &filter); err != nil || !filter.LazyLoadMembers {
		t.Fatalf("filter = %q (%v), want lazy-loaded members", gotQuery.Get("filter"), err)
	}
	if page.Older != "t5" {
		t.Fatalf("Older = %q, want t5", page.Older)
	}

	var ids []string
	byID := map[string]*state.Message{}
	for _, m := range page.Messages {
		ids = append(ids, string(m.EventID))
		byID[string(m.EventID)] = m
	}
	if got, want := strings.Join(ids, ","), "$bobjoin,$hello,$reply,$secret"; got != want {
		t.Fatalf("messages = %s, want %s (oldest first, no edits or thread messages)", got, want)
	}

	hello := byID["$hello"]
	if hello.SenderName != "Alice" || hello.SenderAvatarMXC != "mxc://example.org/alice" || hello.SenderAbbr != state.AbbrFor("Alice") {
		t.Fatalf("hello sender = %q %q %q", hello.SenderName, hello.SenderAvatarMXC, hello.SenderAbbr)
	}
	if hello.Body != "hello there" || !hello.IsEdited {
		t.Fatalf("hello body = %q edited=%v, want Alice's own edit applied and not Mallory's", hello.Body, hello.IsEdited)
	}
	reply := byID["$reply"]
	if reply.SenderName != "Bob" {
		t.Fatalf("reply sender = %q, want Bob from the member event in the page", reply.SenderName)
	}
	if reply.ReplyTo == nil || !reply.ReplyTo.Resolved || reply.ReplyTo.SenderName != "Alice" {
		t.Fatalf("reply target = %+v, want Alice's message from the same page", reply.ReplyTo)
	}
	if secret := byID["$secret"]; secret.DecryptionError == "" {
		t.Fatal("encrypted message should show as undecryptable")
	}
	if p := BuildMessagePreview(byID["$secret"], "", false); p.Kind != state.PreviewDecryptionError {
		t.Fatalf("encrypted preview kind = %v", p.Kind)
	}
}

func TestPreviewRoomHistoryUnknownSenderFallsBackToID(t *testing.T) {
	t.Parallel()
	svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"start":"a","chunk":[
			{"type":"m.room.message","event_id":"$1","sender":"@carol:example.org","origin_server_ts":1,"content":{"msgtype":"m.text","body":"hey"}}
		]}`)
	})
	// A name the Service knows for another room must not leak in.
	svc.roomState.SetMember("!room:example.org", "@carol:example.org", roomstate.Member{DisplayName: "Not from the page"}, false)
	page, err := svc.PreviewRoomHistory(context.Background(), "!room:example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].SenderName != "@carol:example.org" {
		t.Fatalf("messages = %+v", page.Messages)
	}
	if page.Older != "" {
		t.Fatalf("Older = %q, want empty at the start of the history", page.Older)
	}
}

func TestPreviewRoomHistoryDenied(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		body   string
		denied bool
	}{
		{"forbidden", http.StatusForbidden, `{"errcode":"M_FORBIDDEN","error":"not in room"}`, true},
		{"guest access", http.StatusForbidden, `{"errcode":"M_GUEST_ACCESS_FORBIDDEN"}`, true},
		{"server error", http.StatusInternalServerError, `{"errcode":"M_UNKNOWN"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			svc.client.Client.DefaultHTTPRetries = 0
			_, err := svc.PreviewRoomHistory(context.Background(), "!room:example.org", "")
			if err == nil {
				t.Fatal("want an error")
			}
			if got := errors.Is(err, ErrHistoryPreviewDenied); got != tc.denied {
				t.Fatalf("denied = %v, want %v (err %v)", got, tc.denied, err)
			}
		})
	}
}

func TestPreviewRoomHistoryNeedsLogin(t *testing.T) {
	t.Parallel()
	var svc *Service
	if _, err := svc.PreviewRoomHistory(context.Background(), "!room:example.org", ""); !errors.Is(err, mxerr.ErrNotLoggedIn) {
		t.Fatalf("err = %v", err)
	}
	svc = &Service{client: &hicli.HiClient{}}
	if _, err := svc.PreviewRoomHistory(context.Background(), "!room:example.org", ""); !errors.Is(err, mxerr.ErrNotLoggedIn) {
		t.Fatalf("err = %v", err)
	}
}

func TestHistoryPreviewAllowed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		worldReadable, known, want bool
	}{
		{true, true, true},
		{false, true, false},
		{false, false, true},
	} {
		if got := HistoryPreviewAllowed(tc.worldReadable, tc.known); got != tc.want {
			t.Errorf("HistoryPreviewAllowed(%v, %v) = %v", tc.worldReadable, tc.known, got)
		}
	}
}

func TestGetRoomSummaryKeepsWorldReadable(t *testing.T) {
	t.Parallel()
	for _, readable := range []bool{true, false} {
		svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"room_id":            "!room:example.org",
				"num_joined_members": 3,
				"guest_can_join":     false,
				"world_readable":     readable,
				"join_rule":          "public",
			})
		})
		got, err := svc.GetRoomSummary(context.Background(), "!room:example.org", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !got.WorldReadableKnown || got.WorldReadable != readable {
			t.Fatalf("world_readable %v: got readable=%v known=%v", readable, got.WorldReadable, got.WorldReadableKnown)
		}
	}
}

func TestPreviewRoomEventContext(t *testing.T) {
	t.Parallel()
	const (
		roomID  = id.RoomID("!public:example.org")
		eventID = id.EventID("$target")
	)
	svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"start": "tok-older",
			"end":   "tok-newer",
			"events_before": []map[string]any{
				{
					"event_id":         "$before-2",
					"type":             "m.room.message",
					"sender":           "@alice:example.org",
					"origin_server_ts": 2000,
					"content":          map[string]any{"msgtype": "m.text", "body": "second"},
				},
				{
					"event_id":         "$before-1",
					"type":             "m.room.message",
					"sender":           "@alice:example.org",
					"origin_server_ts": 1000,
					"content":          map[string]any{"msgtype": "m.text", "body": "first"},
				},
			},
			"event": map[string]any{
				"event_id":         string(eventID),
				"type":             "m.room.message",
				"sender":           "@bob:example.org",
				"origin_server_ts": 3000,
				"content":          map[string]any{"msgtype": "m.text", "body": "target body"},
			},
			"events_after": []map[string]any{
				{
					"event_id":         "$after-1",
					"type":             "m.room.message",
					"sender":           "@alice:example.org",
					"origin_server_ts": 4000,
					"content":          map[string]any{"msgtype": "m.text", "body": "fourth"},
				},
			},
			"state": []map[string]any{
				{
					"event_id":         "$m1",
					"type":             "m.room.member",
					"state_key":        "@bob:example.org",
					"sender":           "@bob:example.org",
					"origin_server_ts": 500,
					"content":          map[string]any{"membership": "join", "displayname": "Bob"},
				},
			},
		})
	})

	got, err := svc.PreviewRoomEventContext(context.Background(), roomID, eventID)
	if err != nil {
		t.Fatalf("PreviewRoomEventContext: %v", err)
	}
	if got.Older != "tok-older" {
		t.Fatalf("Older = %q, want tok-older", got.Older)
	}
	wantIDs := []id.EventID{"$before-1", "$before-2", eventID, "$after-1"}
	if len(got.Messages) != len(wantIDs) {
		t.Fatalf("len(Messages) = %d, want %d", len(got.Messages), len(wantIDs))
	}
	for i, want := range wantIDs {
		if got.Messages[i].EventID != want {
			t.Errorf("Messages[%d].EventID = %s, want %s", i, got.Messages[i].EventID, want)
		}
	}
	if got.Messages[2].SenderName != "Bob" {
		t.Errorf("target SenderName = %q, want Bob", got.Messages[2].SenderName)
	}
}

func TestPreviewRoomEventContextDenied(t *testing.T) {
	t.Parallel()
	svc := newHistoryPreviewService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"errcode": "M_FORBIDDEN",
			"error":   "You are not in this room",
		})
	})
	if _, err := svc.PreviewRoomEventContext(context.Background(), "!priv:example.org", "$e1"); !errors.Is(err, ErrHistoryPreviewDenied) {
		t.Fatalf("err = %v, want ErrHistoryPreviewDenied", err)
	}
}
