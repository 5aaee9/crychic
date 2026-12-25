// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"crychic/internal/matrix/uia"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
)

func newRegisterTestService(t *testing.T) (*Service, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	dirs := config.Dirs{
		Data:  filepath.Join(tmp, "data"),
		Cache: filepath.Join(tmp, "cache"),
	}
	for _, d := range []string{dirs.Data, dirs.Cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	cacheStore, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), 4*1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	t.Cleanup(func() { _ = cacheStore.Close() })

	store := state.NewStore()
	svc, err := NewService(dirs, zerolog.Nop(), store, cacheStore, func() {})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	svc.onSessionReload = nil
	t.Cleanup(svc.Stop)
	if err := svc.LoadLocal(t.Context()); err != nil {
		t.Fatalf("load local: %v", err)
	}
	return svc, store
}

// writeMinimalPostLoginStub answers the Matrix endpoints HiClient.postLogin
// hits after obtaining credentials (versions, keys upload/query, SSSS check).
func writeMinimalPostLoginStub(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/_matrix/client/versions":
		_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11","v1.12"]}`))
		return true
	case r.URL.Path == "/_matrix/client/v3/keys/upload":
		_, _ = w.Write([]byte(`{"one_time_key_counts":{"signed_curve25519":50}}`))
		return true
	case r.URL.Path == "/_matrix/client/v3/keys/query":
		_, _ = w.Write([]byte(`{"device_keys":{},"master_keys":{},"self_signing_keys":{},"user_signing_keys":{}}`))
		return true
	case strings.Contains(r.URL.Path, "/account_data/"):
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"Not found"}`))
		return true
	case strings.HasPrefix(r.URL.Path, "/_matrix/client/v3/devices/"):
		_, _ = w.Write([]byte(`{}`))
		return true
	default:
		return false
	}
}

func TestDiscoverAndGetFlowsRegistration(t *testing.T) {
	t.Parallel()
	t.Run("oauth prompt create skips legacy register probe", func(t *testing.T) {
		var registerProbed atomic.Bool
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/_matrix/client/versions":
				_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11","v1.15"]}`))
			case "/_matrix/client/v1/auth_metadata":
				_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
					"issuer":                           srv.URL,
					"authorization_endpoint":           srv.URL + "/oauth/authorize",
					"registration_endpoint":            srv.URL + "/oauth/register",
					"token_endpoint":                   srv.URL + "/oauth/token",
					"revocation_endpoint":              srv.URL + "/oauth/revoke",
					"response_types_supported":         []string{"code"},
					"response_modes_supported":         []string{"query"},
					"grant_types_supported":            []string{"authorization_code", "refresh_token"},
					"code_challenge_methods_supported": []string{"S256"},
					"prompt_values_supported":          []string{"login", "create"},
				})
			case "/_matrix/client/v3/login":
				_, _ = w.Write([]byte(`{"flows":[{"type":"m.oauth"}]}`))
			case "/_matrix/client/v3/register":
				registerProbed.Store(true)
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"disabled"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		svc, _ := newRegisterTestService(t)
		info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
		if err != nil {
			t.Fatalf("DiscoverAndGetFlows: %v", err)
		}
		if !info.SupportsOAuth || !info.SupportsOAuthRegister || !info.SupportsRegistration() {
			t.Fatalf("info = %+v, want OAuth register enabled", info)
		}
		if info.SupportsRegister || registerProbed.Load() {
			t.Fatalf("expected legacy /v3/register probe to be skipped on OAuth-only server")
		}
	})

	t.Run("dual oauth and password server probes legacy register too", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/_matrix/client/versions":
				_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11","v1.15"]}`))
			case "/_matrix/client/v1/auth_metadata":
				_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
					"issuer":                           srv.URL,
					"authorization_endpoint":           srv.URL + "/oauth/authorize",
					"registration_endpoint":            srv.URL + "/oauth/register",
					"token_endpoint":                   srv.URL + "/oauth/token",
					"revocation_endpoint":              srv.URL + "/oauth/revoke",
					"response_types_supported":         []string{"code"},
					"response_modes_supported":         []string{"query"},
					"grant_types_supported":            []string{"authorization_code", "refresh_token"},
					"code_challenge_methods_supported": []string{"S256"},
					"prompt_values_supported":          []string{"login", "create"},
				})
			case "/_matrix/client/v3/login":
				_, _ = w.Write([]byte(`{"flows":[{"type":"m.oauth"},{"type":"m.login.password"}]}`))
			case "/_matrix/client/v3/register":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"session":"s","flows":[{"stages":["m.login.dummy"]}]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		svc, _ := newRegisterTestService(t)
		info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
		if err != nil {
			t.Fatalf("DiscoverAndGetFlows: %v", err)
		}
		if !info.SupportsOAuthRegister || !info.SupportsRegister {
			t.Fatalf("info = %+v, want both OAuth and legacy register enabled", info)
		}
	})

	t.Run("legacy register probe detects enabled server", func(t *testing.T) {
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/_matrix/client/versions":
				_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11"]}`))
			case "/_matrix/client/v3/login":
				_, _ = w.Write([]byte(`{"flows":[{"type":"m.login.password"}]}`))
			case "/_matrix/client/v3/register":
				_ = json.UnmarshalRead(r.Body, &gotBody)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"session":"probe-s","flows":[{"stages":["m.login.dummy"]}]}`))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)

		svc, _ := newRegisterTestService(t)
		info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
		if err != nil {
			t.Fatalf("DiscoverAndGetFlows: %v", err)
		}
		if !info.SupportsRegister || !info.SupportsRegistration() || info.SupportsOAuthRegister {
			t.Fatalf("info = %+v, want SupportsRegister=true", info)
		}
		if gotBody["inhibit_login"] != true {
			t.Fatalf("probe body = %v, want inhibit_login=true", gotBody)
		}
		if _, hasUser := gotBody["username"]; hasUser {
			t.Fatalf("probe must not send username: %v", gotBody)
		}
	})

	t.Run("legacy register disabled or empty flows does not break login discovery", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
		}{
			{"forbidden", http.StatusForbidden, `{"errcode":"M_FORBIDDEN","error":"Registration disabled"}`},
			{"empty flows", http.StatusUnauthorized, `{"session":"s","flows":[]}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/_matrix/client/versions":
						_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11"]}`))
					case "/_matrix/client/v3/login":
						_, _ = w.Write([]byte(`{"flows":[{"type":"m.login.password"}]}`))
					case "/_matrix/client/v3/register":
						w.WriteHeader(tc.status)
						_, _ = w.Write([]byte(tc.body))
					default:
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(srv.Close)

				svc, _ := newRegisterTestService(t)
				info, err := svc.DiscoverAndGetFlows(t.Context(), srv.URL)
				if err != nil {
					t.Fatalf("DiscoverAndGetFlows: %v", err)
				}
				if info.SupportsRegister || info.SupportsRegistration() {
					t.Fatalf("info = %+v, want registration disabled", info)
				}
			})
		}
	})
}

func TestRegisterBrowserPromptCreate(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if writeMinimalPostLoginStub(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_matrix/client/v1/auth_metadata":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"issuer":                           srv.URL,
				"authorization_endpoint":           srv.URL + "/oauth/authorize",
				"registration_endpoint":            srv.URL + "/oauth/register",
				"token_endpoint":                   srv.URL + "/oauth/token",
				"revocation_endpoint":              srv.URL + "/oauth/revoke",
				"response_types_supported":         []string{"code"},
				"response_modes_supported":         []string{"query"},
				"grant_types_supported":            []string{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported": []string{"S256"},
				"prompt_values_supported":          []string{"login", "create"},
			})
		case "/oauth/register":
			_, _ = w.Write([]byte(`{"client_id":"crychic-test-client"}`))
		case "/oauth/token":
			_, _ = w.Write([]byte(`{"access_token":"oauth-tok","token_type":"Bearer","expires_in":3600,"refresh_token":"oauth-ref"}`))
		case "/_matrix/client/v3/account/whoami":
			_, _ = w.Write([]byte(`{"user_id":"@newuser:example.org","device_id":"NEWDEV1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	svc, store := newRegisterTestService(t)
	if err := svc.RegisterBrowser(t.Context(), &LoginInfo{HomeserverURL: srv.URL}, nil, AuthBrowser{}); !errors.Is(err, ErrRegisterUnsupported) {
		t.Fatalf("unsupported RegisterBrowser err = %v, want ErrRegisterUnsupported", err)
	}

	var opened string
	info := &LoginInfo{
		HomeserverURL:         srv.URL,
		ServerName:            "example.org",
		PrefillUser:           "ignored",
		SupportsOAuth:         true,
		SupportsOAuthRegister: true,
	}
	err := svc.RegisterBrowser(t.Context(), info, nil, AuthBrowser{Open: func(authURL string) {
		opened = authURL
		go func() {
			u, err := url.Parse(authURL)
			if err != nil {
				return
			}
			q := u.Query()
			cbURL, err := url.Parse(q.Get("redirect_uri"))
			if err != nil {
				return
			}
			cbQ := cbURL.Query()
			cbQ.Set("code", "auth-code-1")
			cbQ.Set("state", q.Get("state"))
			cbURL.RawQuery = cbQ.Encode()
			resp, err := http.Get(cbURL.String())
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
	}})
	if err != nil {
		t.Fatalf("RegisterBrowser: %v", err)
	}
	parsed, err := url.Parse(opened)
	if err != nil {
		t.Fatalf("parse opened URL %q: %v", opened, err)
	}
	if got := parsed.Query().Get("prompt"); got != "create" {
		t.Fatalf("prompt = %q, want create", got)
	}
	if got := parsed.Query().Get("login_hint"); got != "" {
		t.Fatalf("login_hint = %q, want empty for registration", got)
	}
	var acc state.AccountState
	store.WithRLock(func(st *state.Store) { acc = st.Account })
	if !acc.LoggedIn || acc.UserID != "@newuser:example.org" {
		t.Fatalf("account state = %+v, want logged in @newuser:example.org", acc)
	}
}

func TestCheckUsernameAvailable(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/_matrix/client/v3/register/available" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("username") {
		case "free":
			_, _ = w.Write([]byte(`{"available":true}`))
		case "taken":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errcode":"M_USER_IN_USE","error":"User ID already taken."}`))
		case "bad!":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errcode":"M_INVALID_USERNAME","error":"Invalid characters"}`))
		case "bot":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errcode":"M_EXCLUSIVE","error":"Exclusive namespace"}`))
		case "slow":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests"}`))
		case "closed":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"Registration disabled"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}

	if err := checkUsernameAvailable(t.Context(), cli, "   "); !errors.Is(err, ErrUsernameInvalid) {
		t.Fatalf("blank username err = %v, want ErrUsernameInvalid", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("blank username should not hit server, got %d requests", hits.Load())
	}

	cases := []struct {
		name string
		want error
	}{
		{"free", nil},
		{"taken", ErrUsernameInUse},
		{"bad!", ErrUsernameInvalid},
		{"bot", ErrUsernameExclusive},
		{"slow", ErrRegisterRateLimited},
		{"closed", ErrRegisterUnsupported},
	}
	for _, tc := range cases {
		err := checkUsernameAvailable(t.Context(), cli, tc.name)
		if !errors.Is(err, tc.want) {
			t.Errorf("username %q: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestRegisterDummyEndToEnd(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if writeMinimalPostLoginStub(w, r) {
			return
		}
		if r.URL.Path != "/_matrix/client/v3/register" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var body map[string]any
		_ = json.UnmarshalRead(r.Body, &body)
		bodies = append(bodies, body)

		auth, _ := body["auth"].(map[string]any)
		if auth == nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S-dummy","flows":[{"stages":["m.login.dummy"]}]}`))
			return
		}
		if auth["type"] == "m.login.dummy" && auth["session"] == "S-dummy" {
			_, _ = w.Write([]byte(`{"user_id":"@alice:example.org","device_id":"DEVREG1","access_token":"reg-tok"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errcode":"M_UNAUTHORIZED","session":"S-dummy","flows":[{"stages":["m.login.dummy"]}]}`))
	}))
	t.Cleanup(srv.Close)

	svc, store := newRegisterTestService(t)
	err := svc.Register(t.Context(), RegisterRequest{
		HomeserverURL: srv.URL,
		Username:      "alice",
		Password:      "strong-pass-123",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("register requests = %d, want 2 (initial + auto dummy)", len(bodies))
	}
	if bodies[1]["initial_device_display_name"] != "Crychic Desktop" {
		t.Fatalf("device display name = %v, want Crychic Desktop", bodies[1]["initial_device_display_name"])
	}
	var acc state.AccountState
	store.WithRLock(func(st *state.Store) { acc = st.Account })
	if !acc.LoggedIn || acc.UserID != "@alice:example.org" || !acc.VerificationChecked || acc.HasCrossSigning || acc.Verified {
		t.Fatalf("account state = %+v, want logged-in new account ready for recovery setup", acc)
	}
}

func TestRegisterMultiStageTokenTermsAndDummy(t *testing.T) {
	t.Parallel()
	completed := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/_matrix/client/v3/register" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.UnmarshalRead(r.Body, &body)
		auth, _ := body["auth"].(map[string]any)

		writeUIA := func(errCode, errMsg string) {
			done := make([]string, 0, len(completed))
			for k := range completed {
				done = append(done, k)
			}
			slices.Sort(done)
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"session":   "S-multi",
				"completed": done,
				"errcode":   errCode,
				"error":     errMsg,
				"flows": []map[string]any{
					{"stages": []string{"m.login.registration_token", "m.login.terms", "m.login.dummy"}},
				},
				"params": map[string]any{
					"m.login.terms": map[string]any{
						"policies": map[string]any{
							"privacy": map[string]any{
								"version": "2.0",
								"en":      map[string]any{"name": "Privacy Policy", "url": "https://example.org/privacy"},
								"zh":      map[string]any{"name": "隐私政策", "url": "https://example.org/privacy-zh"},
								"bad":     map[string]any{"name": "Bad", "url": "javascript:alert(1)"},
							},
						},
					},
				},
			})
		}

		if auth == nil {
			writeUIA("", "")
			return
		}
		if auth["session"] != "S-multi" {
			writeUIA("M_UNKNOWN", "bad session")
			return
		}
		switch auth["type"] {
		case "m.login.registration_token":
			if auth["token"] != "INVITE-OK" {
				writeUIA("M_UNAUTHORIZED", "Invalid registration token")
				return
			}
			completed["m.login.registration_token"] = true
			writeUIA("", "")
		case "m.login.terms":
			completed["m.login.terms"] = true
			writeUIA("", "")
		case "m.login.dummy":
			if completed["m.login.registration_token"] && completed["m.login.terms"] {
				_, _ = w.Write([]byte(`{"user_id":"@bob:example.org","device_id":"DEV2","access_token":"tok2"}`))
				return
			}
			writeUIA("M_UNAUTHORIZED", "missing stages")
		default:
			writeUIA("M_UNRECOGNIZED", "unknown stage")
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	baseReq := RegisterRequest{Username: "bob", Password: "secret-password"}

	// Step 1: initial attempt asks for registration token.
	_, err = registerAccount(t.Context(), cli, "Crychic", baseReq)
	var need *RegisterUIARequiredError
	if !errors.As(err, &need) || need.NextStage != AuthTypeRegistrationToken || need.StageIndex != 1 || need.StageCount != 3 || need.Rejected {
		t.Fatalf("step 1 err = %#v", err)
	}

	// Empty token fails locally before hitting the server.
	if _, err := registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: baseReq.Username,
		Password: baseReq.Password,
		Auth:     need.Answer("  "),
	}); !errors.Is(err, ErrRegisterTokenRequired) {
		t.Fatalf("empty token err = %v, want ErrRegisterTokenRequired", err)
	}

	// Step 2: wrong token keeps session and marks Rejected with server message.
	_, err = registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: baseReq.Username,
		Password: baseReq.Password,
		Auth:     need.Answer("WRONG"),
	})
	if !errors.As(err, &need) || !need.Rejected || need.Session != "S-multi" || need.NextStage != AuthTypeRegistrationToken || need.ErrorMsg != "Invalid registration token" {
		t.Fatalf("wrong token err = %#v", err)
	}

	// Step 3: right token advances to m.login.terms with sanitized policies.
	_, err = registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: baseReq.Username,
		Password: baseReq.Password,
		Auth:     need.Answer("INVITE-OK"),
	})
	if !errors.As(err, &need) || need.Rejected || need.NextStage != AuthTypeTerms || need.StageIndex != 2 {
		t.Fatalf("terms step err = %#v", err)
	}
	if len(need.Policies) != 1 {
		t.Fatalf("policies = %+v, want 1", need.Policies)
	}
	if _, hasBad := need.Policies[0].Docs["bad"]; hasBad {
		t.Fatalf("non-http policy URL should be ignored: %+v", need.Policies[0].Docs)
	}
	if doc := need.Policies[0].DocFor("zh-Hans"); doc.Name != "隐私政策" || doc.URL != "https://example.org/privacy-zh" {
		t.Fatalf("DocFor(zh-Hans) = %+v", doc)
	}
	if doc := need.Policies[0].DocFor("fr-FR"); doc.Name != "Privacy Policy" || doc.URL != "https://example.org/privacy" {
		t.Fatalf("DocFor(fr-FR) = %+v", doc)
	}

	// Step 4: accepting terms triggers automatic m.login.dummy and finishes registration.
	resp, err := registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: baseReq.Username,
		Password: baseReq.Password,
		Auth:     need.Answer(""),
	})
	if err != nil {
		t.Fatalf("accept terms err = %v", err)
	}
	if resp.UserID != "@bob:example.org" || resp.AccessToken != "tok2" {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestRegisterBrowserFallbackStage(t *testing.T) {
	t.Parallel()
	var browserDone atomic.Bool
	var authBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body map[string]any
		_ = json.UnmarshalRead(r.Body, &body)
		if auth, ok := body["auth"].(map[string]any); ok {
			authBodies = append(authBodies, auth)
		}
		if browserDone.Load() {
			if auth, _ := body["auth"].(map[string]any); auth != nil && auth["type"] == "m.login.terms" {
				_, _ = w.Write([]byte(`{"user_id":"@carol:example.org","device_id":"DEV3","access_token":"tok3"}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S-fb","completed":["m.login.recaptcha"],"flows":[{"stages":["m.login.recaptcha","m.login.terms"]}]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"session":"S-fb","flows":[{"stages":["m.login.recaptcha","m.login.terms"]}]}`))
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}

	_, err = registerAccount(t.Context(), cli, "Crychic", RegisterRequest{Username: "carol", Password: "secret"})
	var need *RegisterUIARequiredError
	if !errors.As(err, &need) || !need.NeedsBrowser() || need.NextStage != mautrix.AuthTypeReCAPTCHA {
		t.Fatalf("step 1 err = %#v", err)
	}
	wantURL := srv.URL + "/_matrix/client/v3/auth/m.login.recaptcha/fallback/web?session=S-fb"
	if need.FallbackURL != wantURL {
		t.Fatalf("FallbackURL = %q, want %q", need.FallbackURL, wantURL)
	}

	// Continuing before completing the browser page sends only session and marks Rejected.
	_, err = registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: "carol",
		Password: "secret",
		Auth:     need.Answer(""),
	})
	if !errors.As(err, &need) || !need.Rejected || need.NextStage != mautrix.AuthTypeReCAPTCHA {
		t.Fatalf("premature continue err = %#v", err)
	}
	if _, hasType := authBodies[0]["type"]; hasType || authBodies[0]["session"] != "S-fb" {
		t.Fatalf("fallback auth body = %v, want only session", authBodies[0])
	}

	// Once browser fallback finishes, continuing advances to m.login.terms.
	browserDone.Store(true)
	_, err = registerAccount(t.Context(), cli, "Crychic", RegisterRequest{
		Username: "carol",
		Password: "secret",
		Auth:     need.Answer(""),
	})
	if !errors.As(err, &need) || need.Rejected || need.NextStage != AuthTypeTerms {
		t.Fatalf("post-browser continue err = %#v", err)
	}
}

func TestSelectRegisterFlowAndErrors(t *testing.T) {
	t.Parallel()
	t.Run("prefers dummy over recaptcha", func(t *testing.T) {
		_, stage, _, ok := selectRegisterFlow([]mautrix.UIAFlow{
			{Stages: []mautrix.AuthType{mautrix.AuthTypeReCAPTCHA, AuthTypeTerms}},
			{Stages: []mautrix.AuthType{mautrix.AuthTypeDummy}},
		}, nil)
		if !ok || stage != mautrix.AuthTypeDummy {
			t.Fatalf("stage = %q, ok = %v, want m.login.dummy", stage, ok)
		}
	})

	t.Run("prefers open terms flow over recaptcha", func(t *testing.T) {
		_, stage, _, ok := selectRegisterFlow([]mautrix.UIAFlow{
			{Stages: []mautrix.AuthType{mautrix.AuthTypeReCAPTCHA, AuthTypeTerms}},
			{Stages: []mautrix.AuthType{AuthTypeTerms}},
		}, nil)
		if !ok || stage != AuthTypeTerms {
			t.Fatalf("stage = %q, ok = %v, want m.login.terms", stage, ok)
		}
	})

	t.Run("keeps server order between recaptcha and registration_token", func(t *testing.T) {
		_, stage, _, ok := selectRegisterFlow([]mautrix.UIAFlow{
			{Stages: []mautrix.AuthType{mautrix.AuthTypeReCAPTCHA}},
			{Stages: []mautrix.AuthType{AuthTypeRegistrationToken}},
		}, nil)
		if !ok || stage != mautrix.AuthTypeReCAPTCHA {
			t.Fatalf("stage = %q, ok = %v, want m.login.recaptcha", stage, ok)
		}
	})

	t.Run("weak password maps to uia.WeakPasswordError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errcode":"M_WEAK_PASSWORD","error":"Password too short"}`))
		}))
		t.Cleanup(srv.Close)
		cli, err := mautrix.NewClient(srv.URL, "", "")
		if err != nil {
			t.Fatal(err)
		}
		_, err = registerAccount(context.Background(), cli, "Crychic", RegisterRequest{Username: "alice", Password: "123"})
		var weak *uia.WeakPasswordError
		if !errors.As(err, &weak) || weak.Reason != "Password too short" {
			t.Fatalf("err = %#v, want uia.WeakPasswordError", err)
		}
	})
}
