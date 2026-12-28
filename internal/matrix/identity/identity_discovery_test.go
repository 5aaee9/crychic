// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package identity

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/state"
)

const aliceHash = "4kenr7N9drpCJ4AfalmlGQVsOn3o2RHjkADUpXJWZUc"

func TestThreePIDHash(t *testing.T) {
	t.Parallel()
	if got := HashThreePID(ThreePIDEmail, "alice@example.com", "matrixrocks"); got != aliceHash {
		t.Errorf("hash = %q", got)
	}
	for _, tc := range []struct {
		medium      ThreePIDMedium
		input, want string
	}{
		{ThreePIDEmail, "Strauß@Example.com", "strauss@example.com"},
		{ThreePIDPhone, " +123 ", "123"}, {ThreePIDPhone, "123", "123"}, {ThreePIDPhone, "+", ""}, {ThreePIDPhone, "12-3", ""}, {ThreePIDPhone, "１２", ""},
	} {
		if got, ok := CanonicalizeThreePID(tc.medium, tc.input); got != tc.want || ok != (tc.want != "") {
			t.Errorf("%q: %q, %v", tc.input, got, ok)
		}
	}
}

func discoveryService(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := "Bearer identity"
		if strings.HasPrefix(r.URL.Path, "/_matrix/client/") {
			want = "Bearer homeserver"
		} else if r.URL.Path == "/_matrix/identity/v2/terms" {
			want = ""
		}
		if r.Header.Get("Authorization") != want {
			t.Errorf("wrong authorization for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	cli, err := mautrix.NewClient(server.URL, "@alice:example.org", "homeserver")
	if err != nil {
		t.Fatal(err)
	}
	s := &Client{store: state.NewStore(), client: func() *hicli.HiClient { return &hicli.HiClient{Client: cli} }, host: discoveryHost{}}
	s.httpClient = server.Client()
	s.store.IdentityServer = state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: server.URL}
	s.token = &identityTokenCache{userID: s.host.SelfUserID(), baseURL: server.URL, token: "identity", verified: true}
	return s
}

func TestLookupThreePIDs(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"cache", "refresh", "persistent", "none", "terms"} {
		t.Run(mode, func(t *testing.T) {
			var details, lookups atomic.Int32
			s := discoveryService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /_matrix/identity/v2/hash_details":
					n := details.Add(1)
					if mode == "terms" {
						w.WriteHeader(403)
						io.WriteString(w, `{"errcode":"M_TERMS_NOT_SIGNED"}`)
						return
					}
					if mode == "none" {
						io.WriteString(w, `{"lookup_pepper":"matrixrocks","algorithms":["none"]}`)
						return
					}
					pepper := "matrixrocks"
					if n > 1 {
						pepper = "new"
					}
					fmt.Fprintf(w, `{"lookup_pepper":%q,"algorithms":["sha256"]}`, pepper)
				case "GET /_matrix/identity/v2/terms":
					io.WriteString(w, `{"policies":{}}`)
				case "POST /_matrix/identity/v2/lookup":
					n := lookups.Add(1)
					var body struct {
						Algorithm string   `json:"algorithm"`
						Pepper    string   `json:"pepper"`
						Addresses []string `json:"addresses"`
					}
					if err := json.UnmarshalRead(r.Body, &body); err != nil {
						t.Error(err)
					}
					pepper := "matrixrocks"
					if mode != "cache" && n > 1 {
						pepper = "new"
					}
					hash := HashThreePID(ThreePIDEmail, "alice@example.com", pepper)
					want := []string{hash, HashThreePID(ThreePIDPhone, "123", pepper)}
					if mode == "cache" && n == 2 {
						want = want[:1]
					}
					if body.Algorithm != "sha256" || body.Pepper != pepper || !slices.Equal(body.Addresses, want) {
						t.Errorf("unexpected lookup %+v", body)
					}
					if mode == "persistent" || mode == "refresh" && n == 1 {
						w.WriteHeader(400)
						io.WriteString(w, `{"errcode":"M_INVALID_PEPPER"}`)
						return
					}
					fmt.Fprintf(w, `{"mappings":{%q:"@alice:example.org"}}`, hash)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			items := []ThreePID{{ThreePIDEmail, "Alice@example.com"}, {ThreePIDEmail, "alice@example.com"}, {ThreePIDPhone, "+123"}, {ThreePIDPhone, "invalid"}}
			got, err := s.LookupThreePIDs(t.Context(), items, "en")
			switch mode {
			case "terms":
				var terms *IdentityTermsRequiredError
				if !errors.As(err, &terms) {
					t.Fatalf("terms: %v", err)
				}
				return
			case "none":
				if !errors.Is(err, ErrIdentityServerUnavailable) || lookups.Load() != 0 {
					t.Fatalf("none: %v", err)
				}
				return
			case "persistent":
				var failure *identityHTTPError
				if !errors.As(err, &failure) || failure.ErrCode != "M_INVALID_PEPPER" {
					t.Fatalf("persistent: %v", err)
				}
			default:
				if err != nil || !maps.Equal(got, map[ThreePID]id.UserID{items[0]: "@alice:example.org", items[1]: "@alice:example.org"}) {
					t.Fatalf("lookup: %v %v", got, err)
				}
			}
			wantDetails := int32(2)
			if mode == "cache" {
				wantDetails = 1
				uid, err := s.LookupThreePID(t.Context(), ThreePIDEmail, items[0].Address, "en")
				if err != nil || uid != "@alice:example.org" {
					t.Fatalf("single: %v %v", uid, err)
				}
			}
			if details.Load() != wantDetails || lookups.Load() != 2 {
				t.Fatalf("details=%d lookups=%d", details.Load(), lookups.Load())
			}
		})
	}
	s := &Client{store: state.NewStore()}
	if _, err := s.LookupThreePID(t.Context(), ThreePIDPhone, "123", "en"); !errors.Is(err, ErrIdentityServerNotConfigured) {
		t.Fatal(err)
	}
}

func TestIdentityValidation(t *testing.T) {
	t.Parallel()
	var phoneSecret atomic.Value
	s := discoveryService(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		secret, _ := body["client_secret"].(string)
		if secret == "" {
			t.Error("missing secret")
		}
		if strings.HasSuffix(r.URL.Path, "/requestToken") && body["send_attempt"] != float64(1) {
			t.Error("missing send_attempt")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /_matrix/identity/v2/validate/email/requestToken":
			if body["email"] == "bad@example.com" {
				w.WriteHeader(400)
				io.WriteString(w, `{"errcode":"M_INVALID_EMAIL"}`)
				return
			}
			if body["email"] != "Alice@example.com" {
				t.Error(body)
			}
		case "POST /_matrix/identity/v2/validate/msisdn/requestToken":
			if body["phone_number"] == "+bad" {
				w.WriteHeader(400)
				io.WriteString(w, `{"errcode":"M_INVALID_ADDRESS"}`)
				return
			}
			if body["country"] != "ZZ" || body["phone_number"] != "+123" {
				t.Error(body)
			}
			phoneSecret.Store(secret)
		case "POST /_matrix/identity/v2/validate/msisdn/submitToken":
			if body["sid"] != "session" || secret != phoneSecret.Load() {
				t.Error("wrong session")
			}
			switch body["token"] {
			case "123":
				io.WriteString(w, `{"success":true}`)
			case "false":
				io.WriteString(w, `{"success":false}`)
			case "expired":
				w.WriteHeader(400)
				io.WriteString(w, `{"errcode":"M_SESSION_EXPIRED"}`)
			default:
				w.WriteHeader(400)
				io.WriteString(w, `{"errcode":"M_TOKEN_INCORRECT"}`)
			}
			return
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		io.WriteString(w, `{"sid":"session"}`)
	})
	ctx := t.Context()
	v, err := s.RequestIdentityEmailValidation(ctx, " Alice@Example.com ", "en")
	if err != nil || v.SID != "session" || v.ClientSecret == "" {
		t.Fatalf("email: %v", err)
	}
	if _, err := s.RequestIdentityEmailValidation(ctx, "bad@example.com", "en"); !errors.Is(err, ErrInvalidEmail) {
		t.Fatal(err)
	}
	if _, err := s.RequestIdentityPhoneValidation(ctx, "+bad", "en"); !errors.Is(err, ErrThreePIDPhoneFormat) {
		t.Fatal(err)
	}
	v, err = s.RequestIdentityPhoneValidation(ctx, " +123 ", "en")
	if err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]error{" 123 ": nil, "false": ErrThreePIDCodeInvalid, "wrong": ErrThreePIDCodeInvalid, "expired": ErrThreePIDNotValidated} {
		if err := s.SubmitIdentityPhoneCode(ctx, v, code, "en"); !errors.Is(err, want) {
			t.Errorf("%s: %v", code, err)
		}
	}
}

func TestIdentityBindUnbind(t *testing.T) {
	t.Parallel()
	s := discoveryService(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /_matrix/client/v3/account/3pid/bind":
			if !maps.Equal(body, map[string]string{"sid": body["sid"], "client_secret": "secret", "id_server": r.Host, "id_access_token": "identity"}) {
				t.Error(body)
			}
			if body["sid"] != "ok" {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"errcode":%q,"error":"unconfirmed"}`, body["sid"])
				return
			}
			io.WriteString(w, "{}")
		case "POST /_matrix/client/v3/account/3pid/unbind":
			if !maps.Equal(body, map[string]string{"medium": "email", "address": body["address"], "id_server": r.Host}) {
				t.Error(body)
			}
			result, _, _ := strings.Cut(body["address"], "@")
			fmt.Fprintf(w, `{"id_server_unbind_result":%q}`, result)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	})
	for sid, want := range map[string]error{"ok": nil, "M_THREEPID_AUTH_FAILED": ErrThreePIDNotValidated, "M_SESSION_NOT_VALIDATED": ErrThreePIDNotValidated, "M_SESSION_EXPIRED": ErrThreePIDNotValidated} {
		if err := s.BindThreePID(t.Context(), &ThreePIDValidation{SID: sid, ClientSecret: "secret"}, "en"); !errors.Is(err, want) {
			t.Errorf("%s: %v", sid, err)
		}
	}
	for result, want := range map[string]error{"success": nil, "no-support": ErrThreePIDUnbindUnsupported} {
		if err := s.UnbindThreePID(t.Context(), ThreePID{ThreePIDEmail, result + "@example.org"}); !errors.Is(err, want) {
			t.Errorf("%s: %v", result, err)
		}
	}
}

func TestIdentityHTTPClientWithoutBoundRouter(t *testing.T) {
	t.Parallel()
	s := &Client{}
	req, err := http.NewRequest(http.MethodGet, "https://example.invalid/.well-known/matrix/client", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.HTTPClient().Transport.(*http.Transport).Proxy(req); err != nil {
		t.Fatal(err)
	}
}

type discoveryHost struct{ Host }

func (discoveryHost) SelfUserID() id.UserID { return "@alice:example.org" }
func (discoveryHost) IsWebURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

func TestLogoutClearsIdentitySession(t *testing.T) {
	s := &Client{token: &identityTokenCache{baseURL: "invalid"}, acceptedTerms: map[string]struct{}{"prior": {}}}
	s.Logout(t.Context())
	if s.token != nil || s.acceptedTerms != nil {
		t.Fatal("identity session not cleared")
	}
}

func TestParseThreePIDQuery(t *testing.T) {
	cases := []struct {
		in   string
		want ThreePID
		ok   bool
	}{
		{" Alice@Example.ORG ", ThreePID{Medium: ThreePIDEmail, Address: "Alice@example.org"}, true},
		{"+81 90-1234-5678", ThreePID{Medium: ThreePIDPhone, Address: "819012345678"}, true},
		{"+1 (415) 555.0100", ThreePID{Medium: ThreePIDPhone, Address: "14155550100"}, true},
		{"+44", ThreePID{}, false},
		{"+0 123 456 789", ThreePID{}, false},
		{"+1234567890123456", ThreePID{}, false},
		{"+1 415 abc", ThreePID{}, false},
		{"09012345678", ThreePID{}, false},
		{"@alice:example.org", ThreePID{}, false},
		{"alice", ThreePID{}, false},
		{"", ThreePID{}, false},
	}
	for _, c := range cases {
		got, ok := ParseThreePIDQuery(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("ParseThreePIDQuery(%q) = %+v, %v; want %+v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
