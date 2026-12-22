// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package identity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

func TestIdentityServerURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ raw, base, host string }{
		{" Example.ORG ", "https://example.org", "example.org"},
		{"HTTPS://EXAMPLE.org:8448/Id///", "https://example.org:8448/Id", "example.org:8448"},
		{"http://example.org/", "http://example.org", "example.org"},
	} {
		if base, err := NormalizeIdentityServerURL(tc.raw); err != nil || base != tc.base {
			t.Errorf("normalize %q: %q %v", tc.raw, base, err)
		}
		if host, err := IdentityServerHost(tc.raw); err != nil || host != tc.host {
			t.Errorf("host %q: %q %v", tc.raw, host, err)
		}
	}
	for _, raw := range []string{" ", "https://", "ftp://example.org", "bad host", "https://:8000", "user@example.org", "example.org/?q=1", "example.org#frag"} {
		if _, err := NormalizeIdentityServerURL(raw); !errors.Is(err, ErrIdentityServerInvalidURL) {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestIdentityServerAccountData(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw  string
		mode state.IdentityServerMode
		base string
	}{
		{"", state.IdentityServerUnset, ""}, {"{}", state.IdentityServerUnset, ""},
		{`{"base_url":null}`, state.IdentityServerDisabled, ""},
		{`{"base_url":"bad url"}`, state.IdentityServerUnset, ""},
		{`{"base_url":"ID.example/"}`, state.IdentityServerConfigured, "https://id.example"},
	} {
		if mode, base := parseIdentityServerAccountData([]byte(tc.raw)); mode != tc.mode || base != tc.base {
			t.Errorf("%q: %d %q", tc.raw, mode, base)
		}
	}
	data, err := json.Marshal(buildIdentityServerAccountData([]byte(`{"future":true}`), nil), json.Deterministic(true))
	if err != nil || string(data) != `{"base_url":null,"future":true}` {
		t.Fatalf("disabled: %s %v", data, err)
	}
}

func TestIdentityServerSync(t *testing.T) {
	t.Parallel()
	svc := &Client{store: state.NewStore()}
	svc.token = &identityTokenCache{baseURL: "https://old"}
	svc.store.IdentityServer = state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: "https://old", SuggestedURL: "https://suggested"}
	svc.store.WithLock(func(st *state.Store) {
		svc.ApplyLocked(st, map[event.Type]*database.AccountData{accountDataIdentityServer: {Content: jsontext.Value(`{"base_url":"https://new"}`)}})
	})
	if got := svc.IdentityServerState(); got.BaseURL != "https://new" || got.SuggestedURL != "https://suggested" || svc.token != nil {
		t.Fatalf("sync: %+v", got)
	}
}
