// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type knockRequestLog struct {
	mu    sync.Mutex
	calls []string
	query map[string]string
	body  map[string]map[string]any
}

func (l *knockRequestLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	key := r.Method + " " + r.URL.Path
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	l.mu.Lock()
	l.calls = append(l.calls, key)
	l.query[key] = r.URL.RawQuery
	l.body[key] = body
	l.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "POST /_matrix/client/v3/knock/!r:example.org":
		_, _ = w.Write([]byte(`{"room_id":"!r:example.org"}`))
	case "POST /_matrix/client/v3/rooms/!r:example.org/leave",
		"POST /_matrix/client/v3/rooms/!r:example.org/invite",
		"POST /_matrix/client/v3/rooms/!r:example.org/kick":
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

func newKnockService(t *testing.T) (*Service, *knockRequestLog) {
	t.Helper()
	log := &knockRequestLog{query: make(map[string]string), body: make(map[string]map[string]any)}
	return newHicliTestService(t, log), log
}

func TestKnockRoomSendsReasonAndVia(t *testing.T) {
	t.Parallel()
	svc, log := newKnockService(t)
	rid, err := svc.KnockRoom(context.Background(), " !r:example.org ", []string{"example.org"}, "  Hi, I am Alice  ")
	if err != nil {
		t.Fatalf("knock: %v", err)
	}
	if rid != "!r:example.org" {
		t.Fatalf("room = %q", rid)
	}
	const key = "POST /_matrix/client/v3/knock/!r:example.org"
	if !slices.Equal(log.calls, []string{key}) {
		t.Fatalf("requests = %v", log.calls)
	}
	if log.query[key] != "via=example.org" {
		t.Fatalf("query = %q", log.query[key])
	}
	if got := log.body[key]["reason"]; got != "Hi, I am Alice" {
		t.Fatalf("reason = %v", got)
	}
}

func TestKnockRoomOmitsEmptyReason(t *testing.T) {
	t.Parallel()
	svc, log := newKnockService(t)
	if _, err := svc.KnockRoom(context.Background(), "!r:example.org", nil, "   "); err != nil {
		t.Fatalf("knock: %v", err)
	}
	if _, ok := log.body["POST /_matrix/client/v3/knock/!r:example.org"]["reason"]; ok {
		t.Fatal("empty reason was sent")
	}
}

func TestAnswerKnocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, log := newKnockService(t)
	if _, err := svc.AcceptKnock(ctx, "!r:example.org", "@alice:example.org"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := svc.DenyKnock(ctx, "!r:example.org", "@bob:example.org"); err != nil {
		t.Fatalf("deny: %v", err)
	}
	if err := svc.WithdrawKnock(ctx, "!r:example.org"); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	want := []string{
		"POST /_matrix/client/v3/rooms/!r:example.org/invite",
		"POST /_matrix/client/v3/rooms/!r:example.org/kick",
		"POST /_matrix/client/v3/rooms/!r:example.org/leave",
	}
	if !slices.Equal(log.calls, want) {
		t.Fatalf("requests = %v", log.calls)
	}
	if got := log.body[want[0]]["user_id"]; got != "@alice:example.org" {
		t.Fatalf("invited %v", got)
	}
	if got := log.body[want[1]]["user_id"]; got != "@bob:example.org" {
		t.Fatalf("kicked %v", got)
	}
}

func memberEvent(userID id.UserID, ts int64, content string) *database.Event {
	key := string(userID)
	return &database.Event{
		Type:      event.StateMember.Type,
		StateKey:  &key,
		Content:   jsontext.Value(content),
		Timestamp: jsontime.UM(time.UnixMilli(ts)),
	}
}

func TestKnockRequestsFromMembers(t *testing.T) {
	t.Parallel()
	got := knockRequestsFromMembers([]*database.Event{
		nil,
		memberEvent("@joined:example.org", 1, `{"membership":"join","displayname":"Joined"}`),
		memberEvent("@late:example.org", 300, `{"membership":"knock","displayname":"Late","reason":" Let me in "}`),
		memberEvent("@early:example.org", 100, `{"membership":"knock","avatar_url":"mxc://example.org/a"}`),
		memberEvent("@banned:example.org", 50, `{"membership":"ban"}`),
		memberEvent("@invited:example.org", 50, `{"membership":"invite"}`),
		memberEvent("@broken:example.org", 50, `{`),
	})
	if len(got) != 2 {
		t.Fatalf("requests = %+v", got)
	}
	early, late := got[0], got[1]
	if early.UserID != "@early:example.org" || late.UserID != "@late:example.org" {
		t.Fatalf("order = %s, %s", early.UserID, late.UserID)
	}
	if early.DisplayName != "@early:example.org" || early.AvatarMXC != "mxc://example.org/a" {
		t.Fatalf("early = %+v", early)
	}
	if late.DisplayName != "Late" || late.Abbr != "L" || late.Reason != "Let me in" {
		t.Fatalf("late = %+v", late)
	}
	if !late.RequestedAt.Equal(time.UnixMilli(300)) {
		t.Fatalf("requested at %v", late.RequestedAt)
	}
}

func TestBuildMembersSkipsKnocks(t *testing.T) {
	t.Parallel()
	const roomID = id.RoomID("!r:example.org")
	s := &Service{roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		roomID: {
			"@member:example.org":  {DisplayName: "Member", Membership: "join"},
			"@invited:example.org": {DisplayName: "Invited", Membership: "invite"},
			"@knock:example.org":   {DisplayName: "Knock", Membership: "knock"},
			"@left:example.org":    {DisplayName: "Left", Membership: "leave"},
		},
	})}
	var got []id.UserID
	for _, m := range s.roomState.Members(roomID, false) {
		got = append(got, m.UserID)
	}
	slices.Sort(got)
	if want := []id.UserID{"@invited:example.org", "@member:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("members = %v", got)
	}
	if n := s.roomState.KnockCount(roomID); n != 1 {
		t.Fatalf("knock requests = %d, want 1", n)
	}
	if n := s.roomState.KnockCount("!other:example.org"); n != 0 {
		t.Fatalf("other room knock requests = %d", n)
	}
}

func TestJoinRuleAllowsKnock(t *testing.T) {
	t.Parallel()
	for rule, want := range map[event.JoinRule]bool{
		event.JoinRuleKnock:           true,
		event.JoinRuleKnockRestricted: true,
		event.JoinRulePublic:          false,
		event.JoinRuleInvite:          false,
		event.JoinRuleRestricted:      false,
		"":                            false,
	} {
		if got := JoinRuleAllowsKnock(rule); got != want {
			t.Errorf("%q: got %v", rule, got)
		}
	}
}
