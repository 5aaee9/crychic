// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/hicli"
	"crychic/internal/matrix/identity"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix"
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestNormalizeEmailAddress(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"":                      "",
		"@alice:example.org":    "",
		"bob":                   "",
		"bob@":                  "",
		"bob@localhost":         "",
		"bob@@example.org":      "",
		"b ob@example.org":      "",
		"bob@exa\u2003mple.org": "",
		"bob@.org":              "",
		"bob@example.":          "",
		"bob@example..org":      "",
		"bob@example.org":       "bob@example.org",
		" Bob+tag@Example.COM ": "Bob+tag@example.com",
	} {
		got, ok := identity.NormalizeEmailAddress(raw)
		if got != want || ok != (want != "") || identity.LooksLikeEmail(raw) != ok {
			t.Errorf("%q: got %q, %v; want %q", raw, got, ok, want)
		}
	}
}

func TestInviteByEmailPrerequisites(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HS request %s", r.URL)
		http.NotFound(w, r)
	}))
	invite := func(addr string) error { return s.InviteByEmail(t.Context(), thirdPartyRoom, addr, "en") }
	if err := invite("bad"); !errors.Is(err, identity.ErrInvalidEmail) {
		t.Fatal(err)
	}
	if err := invite("bob@example.org"); !errors.Is(err, identity.ErrIdentityServerNotConfigured) {
		t.Fatal(err)
	}
	s.store.IdentityServer.Mode = state.IdentityServerDisabled
	if err := invite("bob@example.org"); !errors.Is(err, identity.ErrIdentityServerNotConfigured) {
		t.Fatal(err)
	}
	is := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_matrix/identity/v2/account/register":
			io.WriteString(w, `{"token":"identity"}`)
		case "/_matrix/identity/v2/account":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"errcode":"M_TERMS_NOT_SIGNED"}`)
		case "/_matrix/identity/v2/terms":
			io.WriteString(w, `{"policies":{"privacy":{"version":"1","en":{"name":"Privacy","url":"https://id/en"}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer is.Close()

	configureTestIdentity(t, s, is.URL)
	var terms *identity.IdentityTermsRequiredError
	if err := invite("bob@example.org"); !errors.As(err, &terms) {
		t.Fatalf("unsigned terms: %v", err)
	}
}

func emailInviteBody() map[string]string {
	return map[string]string{"id_server": "id.example.org", "id_access_token": "identity", "medium": "email", "address": "bob@example.org"}
}

func membershipTestService(t *testing.T, action string, want map[string]string, status int, response string) *Service {
	var calls atomic.Int32
	s := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/_matrix/client/v3/rooms/!room:example.org/"+action || r.Header.Get("Authorization") != "Bearer homeserver" {
			t.Errorf("unexpected request or authorization: %s %s", r.Method, r.URL)
		}
		var body map[string]string
		if err := json.UnmarshalRead(r.Body, &body); err != nil || !maps.Equal(body, want) {
			t.Errorf("body = %v, want %v: %v", body, want, err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, response)
	}))
	t.Cleanup(func() {
		if n := calls.Load(); n != 1 {
			t.Errorf("got %d membership requests, want 1", n)
		}
	})
	s.client.Client.AccessToken = "homeserver"
	const base = "https://id.example.org"
	configureTestIdentity(t, s, base)
	s.identity.HTTPClient().Transport = inviteIdentityTransport{}
	if _, _, _, err := s.identity.Ready(t.Context(), "en"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestInviteByEmail(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status   int
		response string
		want     error
	}{
		{200, "{}", nil},
		{403, `{"errcode":"M_INVITE_BLOCKED"}`, ErrInviteBlocked},
		{400, `{"errcode":"M_THREEPID_MEDIUM_NOT_SUPPORTED"}`, identity.ErrThreePIDUnsupported},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			s := membershipTestService(t, "invite", emailInviteBody(), tc.status, tc.response)
			if err := s.InviteByEmail(t.Context(), thirdPartyRoom, " bob@Example.org ", "en"); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestInviteTarget(t *testing.T) {
	t.Parallel()
	for target, body := range map[string]map[string]string{" @bob:example.org ": {"user_id": "@bob:example.org"}, " bob@Example.org ": emailInviteBody()} {
		t.Run(target, func(t *testing.T) {
			s := membershipTestService(t, "invite", body, 200, "{}")
			if _, err := s.InviteTarget(t.Context(), thirdPartyRoom, target, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type inviteIdentityTransport struct{}

func (inviteIdentityTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"token":"identity"}`))}, nil
}

func configureTestIdentity(t *testing.T, s *Service, base string) {
	t.Helper()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/openid/request_token") {
			t.Errorf("unexpected request: %s", r.URL)
		}
		io.WriteString(w, `{"access_token":"openid"}`)
	}))
	t.Cleanup(hs.Close)
	cli, err := mautrix.NewClient(hs.URL, "@alice:example.org", "homeserver")
	if err != nil {
		t.Fatal(err)
	}
	s.store.IdentityServer = state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: base}
	hc := &hicli.HiClient{Client: cli}
	s.identity = identity.New(identityHost{s}, func() *hicli.HiClient { return hc }, s.store, s.log)
	s.identity.HTTPClient().Transport = http.DefaultTransport
}
