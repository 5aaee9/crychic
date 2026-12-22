// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/uia"
	"crychic/internal/state"
)

func TestIdentityServerFlow(t *testing.T) {
	t.Parallel()
	for _, flow := range []string{"connect", "terms", "refresh"} {
		t.Run(flow, func(t *testing.T) {
			var openID, register, ping, accounts, logout atomic.Int32
			var signed atomic.Bool
			var settings, terms atomic.Pointer[string]
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer homeserver" {
					t.Error("missing homeserver auth")
				}
				if strings.HasSuffix(r.URL.Path, "/openid/request_token") && r.Method == "POST" {
					openID.Add(1)
					io.WriteString(w, `{"access_token":"openid","token_type":"Bearer","matrix_server_name":"example.org","expires_in":3600}`)
					return
				}
				_, typ, ok := strings.Cut(r.URL.Path, "/account_data/")
				if !ok || (typ != "m.identity_server" && typ != "m.accepted_terms") {
					t.Errorf("unexpected HS request %s", r.URL)
					http.NotFound(w, r)
					return
				}
				if r.Method == "GET" {
					io.WriteString(w, `{"accepted":["prior","prior"],"future":true}`)
					return
				}
				if r.Method != "PUT" {
					t.Errorf("unexpected HS method %s", r.Method)
				}
				body, _ := io.ReadAll(r.Body)
				raw := string(body)
				if typ == "m.identity_server" {
					settings.Store(&raw)
				} else {
					terms.Store(&raw)
				}
				io.WriteString(w, "{}")
			}))
			defer hs.Close()
			is := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path, ok := strings.CutPrefix(r.URL.Path, "/_matrix/identity/v2")
				if !ok {
					t.Errorf("unexpected IS path %s", r.URL)
				}
				want := ""
				if path == "/account" || path == "/account/logout" || (path == "/terms" && r.Method == "POST") {
					want = fmt.Sprintf("Bearer identity%d", register.Load())
				}
				if r.Header.Get("Authorization") != want {
					t.Errorf("wrong IS authorization for %s", path)
				}
				body, _ := io.ReadAll(r.Body)
				if strings.Contains(string(body), "homeserver") {
					t.Error("homeserver token leaked")
				}
				switch r.Method + " " + path {
				case "GET ":
					ping.Add(1)
				case "POST /account/register":
					if gjson.GetBytes(body, "access_token").Str != "openid" {
						t.Errorf("bad registration: %s", body)
					}
					fmt.Fprintf(w, `{"token":"identity%d"}`, register.Add(1))
					return
				case "GET /account":
					n := accounts.Add(1)
					if flow == "refresh" && n == 1 {
						w.WriteHeader(401)
						io.WriteString(w, `{"errcode":"M_UNKNOWN_TOKEN"}`)
						return
					}
					if flow == "terms" && !signed.Load() {
						w.WriteHeader(403)
						io.WriteString(w, `{"errcode":"M_TERMS_NOT_SIGNED"}`)
						return
					}
				case "GET /terms":
					io.WriteString(w, `{"policies":{"privacy":{"version":"1","de":{"name":"DE","url":"https://id/de"},"en":{"name":"Privacy","url":"https://id/en"}}}}`)
					return
				case "POST /terms":
					if gjson.GetBytes(body, "user_accepts").Raw != `["https://id/en"]` {
						t.Errorf("terms: %s", body)
					}
					signed.Store(true)
				case "POST /account/logout":
					logout.Add(1)
				default:
					t.Errorf("unexpected IS request %s %s", r.Method, path)
				}
				io.WriteString(w, "{}")
			}))
			defer is.Close()
			cli, err := mautrix.NewClient(hs.URL, "@alice:example.org", "homeserver")
			if err != nil {
				t.Fatal(err)
			}
			svc := &Service{store: state.NewStore(), client: &hicli.HiClient{Client: cli}, onChange: func() {}}
			svc.initFeatures()
			svc.identity.HTTPClient().Transport = is.Client().Transport
			svc.store.Account.UserID = cli.UserID
			ctx := t.Context()
			base, err := svc.identity.ConnectIdentityServer(ctx, is.URL, "zh-Hans")
			if flow == "terms" {
				var required *identity.IdentityTermsRequiredError
				if !errors.As(err, &required) || required.ServerURL != is.URL || !slices.Equal(required.Policies, []identity.IdentityPolicy{{ID: "privacy", Version: "1", Name: "Privacy", URL: "https://id/en"}}) || settings.Load() != nil {
					t.Fatalf("terms challenge: %+v %v", required, err)
				}
				if err := svc.identity.AcceptIdentityTerms(ctx, is.URL, []string{required.Policies[0].URL}); err != nil {
					t.Fatal(err)
				}
				if raw := terms.Load(); raw == nil || gjson.Get(*raw, "accepted").Raw != `["prior","https://id/en"]` || !gjson.Get(*raw, "future").Bool() {
					got := "<nil>"
					if raw != nil {
						got = *raw
					}
					t.Fatalf("accepted terms: %s", got)
				}
				base, err = svc.identity.ConnectIdentityServer(ctx, is.URL, "zh-Hans")
			}
			if err != nil || base != is.URL || svc.identity.IdentityServerState().BaseURL != base {
				t.Fatalf("connect: %s %v", base, err)
			}
			if raw := settings.Load(); raw == nil || gjson.Get(*raw, "base_url").Str != base {
				t.Fatal("missing identity account data")
			}
			if _, _, token, err := svc.identity.Ready(ctx, "en"); err != nil || token == "" {
				t.Fatalf("ready: %v", err)
			}
			var attempts, pings, checks int32 = 1, 1, 1
			if flow == "refresh" {
				attempts++
				checks++
			}
			if flow == "terms" {
				pings++
				checks++
			}
			if openID.Load() != attempts || register.Load() != attempts || accounts.Load() != checks || ping.Load() != pings {
				t.Fatalf("OpenID=%d register=%d account=%d ping=%d", openID.Load(), register.Load(), accounts.Load(), ping.Load())
			}
			if err := svc.identity.DisconnectIdentityServer(ctx); err != nil {
				t.Fatal(err)
			}
			if logout.Load() != 1 || svc.identity.Clear() != nil || svc.identity.IdentityServerState().Mode != state.IdentityServerDisabled || gjson.Get(*settings.Load(), "base_url").Raw != "null" {
				t.Fatal("disconnect failed")
			}
		})
	}
}

func TestIdentityServerLogout(t *testing.T) {
	t.Parallel()
	var called atomic.Bool
	is := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_matrix/identity/v2/account/register" {
			io.WriteString(w, `{"token":"identity"}`)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/_matrix/identity/v2/account/logout" && r.Header.Get("Authorization") == "Bearer identity" {
			called.Store(true)
		}
		io.WriteString(w, "{}")
	}))
	defer is.Close()
	dirs := config.Dirs{Data: t.TempDir(), Cache: t.TempDir()}
	c, err := cache.Open(dirs.Cache+"/cache.db", 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	svc, err := NewService(dirs, zerolog.Nop(), state.NewStore(), c, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	if err := svc.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	configureTestIdentity(t, svc, is.URL)
	if _, _, _, err := svc.identity.Ready(t.Context(), "en"); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) {
		svc.identity.ApplyLocked(st, map[event.Type]*database.AccountData{{Type: "m.accepted_terms"}: {Content: jsontext.Value(`{"accepted":["prior"]}`)}})
	})
	if err := svc.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !called.Load() || svc.identity.Clear() != nil {
		t.Fatal("identity session not cleared")
	}
}

func TestAddThreePIDUIA(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	svc := NewLocalService(state.NewStore())
	svc.client = &hicli.HiClient{Client: cli, Account: &database.Account{UserID: "@alice:example.org"}}
	ctx := context.Background()
	v := &identity.ThreePIDValidation{ClientSecret: "C", SID: "S1"}

	var uiaErr *uia.RequiredError
	if err := svc.Identity().AddThreePID(ctx, v, nil); !errors.As(err, &uiaErr) || !uiaErr.PasswordFlow {
		t.Fatalf("first attempt = %v", err)
	}
	if err := svc.Identity().AddThreePID(ctx, v, &uia.Auth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("authenticated attempt = %v", err)
	}
	last := bodies[len(bodies)-1]
	if last["client_secret"] != "C" || last["sid"] != "S1" {
		t.Fatalf("body = %v", last)
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatal("the first attempt should carry no auth")
	}
}
