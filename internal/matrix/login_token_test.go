// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"

	"crychic/internal/state"
)

// loginTokenServer answers POST /_matrix/client/v1/login/get_token like a
// server that always asks for the password first, and records each body.
func loginTokenServer(t *testing.T, bodies *[]map[string]any, answer func(w http.ResponseWriter)) *mautrix.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v1/login/get_token" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body %q: %v", raw, err)
		}
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		auth, _ := body["auth"].(map[string]any)
		switch {
		case auth == nil:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{}}`))
		case auth["password"] != "right":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{},"errcode":"M_FORBIDDEN","error":"Invalid password"}`))
		default:
			answer(w)
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestGenerateLoginTokenUIA(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := loginTokenServer(t, &bodies, func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"login_token":"tok-123","expires_in_ms":120000}`))
	})
	ctx := context.Background()
	start := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	now := func() time.Time { return start }

	_, err := generateLoginToken(ctx, cli, "@alice:example.org", nil, now)
	var uia *uia.RequiredError
	if !errors.As(err, &uia) || uia.Session != "S" || !uia.PasswordFlow || uia.Rejected {
		t.Fatalf("first attempt = %#v", err)
	}
	// The spec makes the request body required, so even the first attempt
	// sends an object, just without auth.
	if bodies[0] == nil {
		t.Fatal("first attempt sent no JSON object")
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatalf("first attempt should not send auth: %v", bodies[0])
	}

	_, err = generateLoginToken(ctx, cli, "@alice:example.org", uia.Answer("wrong"), now)
	if !errors.As(err, &uia) || !uia.Rejected {
		t.Fatalf("wrong password = %#v, want rejected UIA", err)
	}

	tok, err := generateLoginToken(ctx, cli, "@alice:example.org", uia.Answer("right"), now)
	if err != nil {
		t.Fatalf("right password: %v", err)
	}
	if tok.Token != "tok-123" || !tok.ExpiresAt.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("token = %+v", tok)
	}
	auth := bodies[2]["auth"].(map[string]any)
	if auth["type"] != "m.login.password" || auth["session"] != "S" {
		t.Fatalf("auth = %v", auth)
	}
	ident, _ := auth["identifier"].(map[string]any)
	if ident["user"] != "@alice:example.org" {
		t.Fatalf("identifier = %v", auth["identifier"])
	}
}

func TestGenerateLoginTokenErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"rate limited", http.StatusTooManyRequests, `{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":60000}`, ErrLoginTokenRateLimited},
		{"not allowed", http.StatusBadRequest, `{"errcode":"M_UNKNOWN","error":"Not allowed"}`, ErrLoginTokenUnavailable},
		{"forbidden", http.StatusForbidden, `{"errcode":"M_FORBIDDEN","error":"Not allowed"}`, ErrLoginTokenUnavailable},
		{"no endpoint", http.StatusNotFound, `{}`, ErrLoginTokenUnavailable},
		{"unrecognized", http.StatusNotFound, `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`, ErrLoginTokenUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bodies []map[string]any
			cli := loginTokenServer(t, &bodies, func(w http.ResponseWriter) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, err := generateLoginToken(context.Background(), cli, "@alice:example.org", &uia.Auth{Session: "S", Password: "right"}, time.Now)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestGenerateLoginTokenIncompleteResponse(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"expires_in_ms":120000}`, `{"login_token":"tok"}`, `{"login_token":"tok","expires_in_ms":0}`} {
		var bodies []map[string]any
		cli := loginTokenServer(t, &bodies, func(w http.ResponseWriter) { _, _ = w.Write([]byte(body)) })
		tok, err := generateLoginToken(context.Background(), cli, "@alice:example.org", &uia.Auth{Session: "S", Password: "right"}, time.Now)
		if err == nil {
			t.Fatalf("%s: token = %+v, want an error", body, tok)
		}
	}
}

func TestLoginTokenRemaining(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	tok := LoginToken{Token: "tok", ExpiresAt: start.Add(time.Minute)}
	if got := tok.Remaining(start.Add(15 * time.Second)); got != 45*time.Second {
		t.Fatalf("Remaining = %v, want 45s", got)
	}
	if tok.Expired(start.Add(59 * time.Second)) {
		t.Fatal("token expired a second early")
	}
	if !tok.Expired(start.Add(time.Minute)) || tok.Remaining(start.Add(2*time.Minute)) != 0 {
		t.Fatal("token should be expired once ExpiresAt is reached")
	}
	if !(LoginToken{}).Expired(start) {
		t.Fatal("an empty token is never usable")
	}
}

func TestParseServerCapabilitiesGetLoginToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"absent", `{"capabilities":{}}`, false},
		{"enabled", `{"capabilities":{"m.get_login_token":{"enabled":true}}}`, true},
		{"disabled", `{"capabilities":{"m.get_login_token":{"enabled":false}}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseServerCapabilities(parseCapsJSON(t, tt.raw), nil, nil); got.CanGetLoginToken != tt.want {
				t.Fatalf("CanGetLoginToken = %v, want %v", got.CanGetLoginToken, tt.want)
			}
		})
	}
	if defaultServerCapabilities().CanGetLoginToken {
		t.Fatal("login codes should not be offered before capabilities load")
	}
	if parseServerCapabilities(nil, nil, nil).CanGetLoginToken {
		t.Fatal("login codes should not be offered when the server lists no capabilities")
	}
}

// loginTokenHomeserver is a legacy-login homeserver whose GET /login lists
// flows and whose POST /login accepts only the m.login.token "good-token".
func loginTokenHomeserver(t *testing.T, flows string, logins *[]map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if writeMinimalPostLoginStub(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_matrix/client/v3/login" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(flows))
		case r.URL.Path == "/_matrix/client/v3/login" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.UnmarshalRead(r.Body, &body)
			*logins = append(*logins, body)
			if body["type"] != "m.login.token" || body["token"] != "good-token" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"Invalid login token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"user_id":"@alice:example.org","device_id":"NEWDEV","access_token":"new-access"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDiscoverAndGetFlowsLoginToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		flows string
		want  bool
	}{
		{"get_login_token", `{"flows":[{"type":"m.login.password"},{"type":"m.login.token","get_login_token":true}]}`, true},
		{"token only", `{"flows":[{"type":"m.login.token","get_login_token":true}]}`, true},
		// An m.login.token flow alone is how SSO finishes; it says nothing
		// about tokens from another device.
		{"sso token", `{"flows":[{"type":"m.login.sso"},{"type":"m.login.token"}]}`, false},
		{"flag off", `{"flows":[{"type":"m.login.password"},{"type":"m.login.token","get_login_token":false}]}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logins []map[string]any
			srv := loginTokenHomeserver(t, tt.flows, &logins)
			svc, _ := newRegisterTestService(t)
			info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
			if err != nil {
				t.Fatalf("DiscoverAndGetFlows: %v", err)
			}
			if info.SupportsLoginToken != tt.want {
				t.Fatalf("SupportsLoginToken = %v, want %v (info %+v)", info.SupportsLoginToken, tt.want, info)
			}
		})
	}
}

func TestLoginWithToken(t *testing.T) {
	t.Parallel()
	flows := `{"flows":[{"type":"m.login.password"},{"type":"m.login.token","get_login_token":true}]}`

	t.Run("signs in", func(t *testing.T) {
		var logins []map[string]any
		srv := loginTokenHomeserver(t, flows, &logins)
		svc, store := newRegisterTestService(t)
		info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.LoginWithToken(t.Context(), info, "  good-token\n"); err != nil {
			t.Fatalf("LoginWithToken: %v", err)
		}
		if len(logins) != 1 || logins[0]["token"] != "good-token" || logins[0]["initial_device_display_name"] == nil {
			t.Fatalf("login bodies = %v", logins)
		}
		var acc state.AccountState
		store.WithRLock(func(st *state.Store) { acc = st.Account })
		if !acc.LoggedIn || acc.UserID != "@alice:example.org" || acc.DeviceID != "NEWDEV" {
			t.Fatalf("account = %+v, want signed in as the new device", acc)
		}
	})

	t.Run("refused token", func(t *testing.T) {
		var logins []map[string]any
		srv := loginTokenHomeserver(t, flows, &logins)
		svc, store := newRegisterTestService(t)
		info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.LoginWithToken(t.Context(), info, "used-token"); !errors.Is(err, ErrLoginTokenInvalid) {
			t.Fatalf("err = %v, want ErrLoginTokenInvalid", err)
		}
		var acc state.AccountState
		store.WithRLock(func(st *state.Store) { acc = st.Account })
		if acc.LoggedIn {
			t.Fatal("a refused token must not sign in")
		}
	})

	t.Run("checked before any request", func(t *testing.T) {
		svc, _ := newRegisterTestService(t)
		if err := svc.LoginWithToken(t.Context(), &LoginInfo{HomeserverURL: "http://127.0.0.1:1", SupportsPassword: true}, "tok"); !errors.Is(err, ErrLoginTokenUnsupported) {
			t.Fatalf("unsupported server: err = %v", err)
		}
		if err := svc.LoginWithToken(t.Context(), nil, "tok"); !errors.Is(err, ErrLoginTokenUnsupported) {
			t.Fatalf("nil info: err = %v", err)
		}
		if err := svc.LoginWithToken(t.Context(), &LoginInfo{HomeserverURL: "http://127.0.0.1:1", SupportsLoginToken: true}, " \t"); !errors.Is(err, ErrLoginTokenEmpty) {
			t.Fatalf("blank token: err = %v", err)
		}
	})
}
