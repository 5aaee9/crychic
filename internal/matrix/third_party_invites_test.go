// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
)

const thirdPartyRoom id.RoomID = "!room:example.org"

func thirdPartyEvent(token, content string, ts int64) *database.Event {
	ev := &database.Event{RoomID: thirdPartyRoom, Sender: "@alice:example.org", Type: event.StateThirdPartyInvite.Type, StateKey: &token, Content: []byte(content)}
	ev.Timestamp.Time = time.Unix(ts, 0)
	return ev
}

func TestThirdPartyInviteStatus(t *testing.T) {
	s := &Service{}
	for _, tc := range []struct {
		content, unsigned string
		kind              state.StatusKind
		value             string
	}{
		{`{"display_name":" Bob "}`, "", state.StatusThirdPartyInvite, "Bob"},
		{`{"public_key":"key"}`, "", state.StatusThirdPartyInvite, ""},
		{`{"public_keys":[{}]}`, "", state.StatusThirdPartyInvite, ""},
		{"{}", `{"prev_content":{"display_name":" Bob "}}`, state.StatusThirdPartyInviteRevoked, "Bob"},
		{"{}", "", state.StatusThirdPartyInviteRevoked, ""},
	} {
		ev := thirdPartyEvent("token", tc.content, 1)
		ev.Unsigned = []byte(tc.unsigned)
		m := s.convertEvent(ev)
		if m == nil || m.StatusKind != tc.kind || m.StatusValue != tc.value || m.StatusTarget != "" || m.StatusTargetName != "" {
			t.Fatalf("%+v: unexpected message %+v", tc, m)
		}
		if p := BuildMessagePreview(m, "", false); p.Kind != state.PreviewStatus {
			t.Fatalf("unexpected preview %+v", p)
		}
	}
	ev := thirdPartyEvent("token", `{"display_name":"Bob"}`, 1)
	ev.RedactedBy = "$redaction"
	if m := s.convertEvent(ev); m != nil {
		t.Fatalf("redacted invite: %+v", m)
	}
}

func TestPendingThirdPartyInvites(t *testing.T) {
	s := &Service{memberNames: make(map[id.RoomID]map[id.UserID]memberMeta)}
	cache := func(ev *database.Event) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cacheStateEventLocked(thirdPartyRoom, ev)
	}
	check := func(tokens ...string) {
		t.Helper()
		got := s.GetPendingThirdPartyInvites(t.Context(), thirdPartyRoom)
		if n := s.PendingThirdPartyInviteCount(thirdPartyRoom); n != len(tokens) || n != len(got) {
			t.Fatalf("count %d, items %+v, want %v", n, got, tokens)
		}
		for i, token := range tokens {
			if got[i].Token != token || got[i].SenderName != "Alice" {
				t.Fatalf("items %+v, want %v", got, tokens)
			}
		}
	}
	key := "@alice:example.org"
	member := &database.Event{Type: event.StateMember.Type, StateKey: &key, Content: []byte(`{"displayname":"Alice","third_party_invite":{"signed":{"token":"a"}}}`)}
	cache(member)
	const active = `{"public_key":"key"}`
	cache(thirdPartyEvent("a", active, 1))
	cache(thirdPartyEvent("b", active, 3))
	cache(thirdPartyEvent("d", active, 2))
	cache(thirdPartyEvent("c", active, 2))
	check("c", "d", "b")
	cache(thirdPartyEvent("d", "{}", 4))
	check("c", "b")
	member.Content = []byte(`{"third_party_invite":{"signed":{"token":"b"}}}`)
	cache(member)
	check("c")
}

func TestThirdPartyInviteClearState(t *testing.T) {
	s := newHicliTestService(t, http.NotFoundHandler())
	key := "@bob:example.org"
	s.mu.Lock()
	s.cacheStateEventLocked(thirdPartyRoom, thirdPartyEvent("pending", `{"public_key":"key"}`, 1))
	s.cacheStateEventLocked(thirdPartyRoom, &database.Event{Type: event.StateMember.Type, StateKey: &key, Content: []byte(`{"third_party_invite":{"signed":{"token":"claimed"}}}`)})
	s.mu.Unlock()
	s.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.thirdPartyInvites) != 0 || len(s.exchangedThirdPartyTokens) != 0 {
		t.Fatal("invite caches survived ClearState")
	}
}

func TestRevokeThirdPartyInvite(t *testing.T) {
	s := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if r.Method != "PUT" || r.URL.Path != "/_matrix/client/v3/rooms/!room:example.org/state/m.room.third_party_invite/token" || err != nil || strings.TrimSpace(string(body)) != "{}" {
			t.Errorf("unexpected request %s %s %q: %v", r.Method, r.URL.Path, body, err)
		}
		io.WriteString(w, `{"event_id":"$revoked"}`)
	}))
	s.mu.Lock()
	s.cacheStateEventLocked(thirdPartyRoom, thirdPartyEvent("token", `{"display_name":"Bob"}`, 1))
	s.mu.Unlock()
	if s.PendingThirdPartyInviteCount(thirdPartyRoom) != 1 {
		t.Fatal("missing invite")
	}
	if err := s.RevokeThirdPartyInvite(t.Context(), thirdPartyRoom, "token"); err != nil {
		t.Fatal(err)
	}
	if s.PendingThirdPartyInviteCount(thirdPartyRoom) != 0 {
		t.Fatal("invite not removed")
	}
}
