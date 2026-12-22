// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/secretstore/secretstoretest"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
)

func guestDenied(w http.ResponseWriter) {
	w.WriteHeader(403)
	io.WriteString(w, `{"errcode":"M_GUEST_ACCESS_FORBIDDEN","error":"guest"}`)
}

func TestGuestRegistrationErrors(t *testing.T) {
	t.Parallel()
	s, _ := newRegisterTestService(t)
	for _, tc := range []struct {
		code   string
		status int
		want   error
	}{{"M_FORBIDDEN", 403, ErrGuestRegistrationUnsupported}, {"M_GUEST_ACCESS_FORBIDDEN", 403, ErrGuestRegistrationUnsupported}, {"M_UNKNOWN", 403, ErrGuestRegistrationUnsupported}, {"M_UNRECOGNIZED", 400, ErrGuestRegistrationUnsupported}, {"M_NOT_FOUND", 404, ErrGuestRegistrationUnsupported}, {"M_LIMIT_EXCEEDED", 429, ErrRegisterRateLimited}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, `{"errcode":"`+tc.code+`"}`)
		}))
		err := s.RegisterGuest(t.Context(), srv.URL)
		srv.Close()
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.code, err)
		}
	}
}

func TestGuestJoinAndLogout(t *testing.T) {
	t.Parallel()
	var revoked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/register"):
			body, _ := io.ReadAll(r.Body)
			if string(body) != "{}" || r.URL.Query().Get("kind") != "guest" || r.Method != "POST" {
				t.Error("bad guest request")
			}
			io.WriteString(w, `{"user_id":"@guest:test","access_token":"g"}`)
		case strings.HasSuffix(r.URL.Path, "/logout"):
			revoked.Store(true)
			guestDenied(w)
		case strings.HasSuffix(r.URL.Path, "/join/!closed:test"):
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"Guest access not allowed"}`)
		case strings.HasSuffix(r.URL.Path, "/join/!open:test"):
			io.WriteString(w, `{"room_id":"!open:test"}`)
		case strings.HasSuffix(r.URL.Path, "/versions"):
			writeMinimalPostLoginStub(w, r)
		default:
			guestDenied(w)
		}
	}))
	defer srv.Close()
	s, _ := newRegisterTestService(t)
	ctx := t.Context()
	if err := s.RegisterGuest(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	if rid, err := s.JoinRoom(ctx, "!open:test", nil); err != nil || rid != "!open:test" {
		t.Fatal(rid, err)
	}
	if _, err := s.JoinRoom(ctx, "!closed:test", nil); !errors.Is(err, ErrGuestAccessForbidden) {
		t.Fatal(err)
	}
	if _, err := s.CreateRoom(ctx, CreateRoomOptions{Name: "test"}); !errors.Is(err, ErrGuestAccessForbidden) {
		t.Fatal(err)
	}
	if err := s.Logout(ctx); err != nil || !revoked.Load() || s.IsGuest() {
		t.Fatalf("logout: %v", err)
	}
}

func TestGuestUpgrade(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"m.login.dummy", "m.login.terms", "m.login.registration_token"} {
		t.Run(stage, func(t *testing.T) {
			fullID := "@g:test"
			var uploaded atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/keys/upload") {
					uploaded.Store(true)
				}
				if writeMinimalPostLoginStub(w, r) {
					return
				}
				if !strings.HasSuffix(r.URL.Path, "/register") {
					guestDenied(w)
					return
				}
				if r.URL.Query().Get("kind") == "guest" {
					io.WriteString(w, `{"user_id":"@g:test","device_id":"G","access_token":"g"}`)
					return
				}
				if r.Header.Get("Authorization") != "" || r.URL.Query().Get("kind") != "user" {
					t.Error("unexpected authorization or kind")
				}
				var body struct {
					Username   string         `json:"username"`
					GuestToken string         `json:"guest_access_token"`
					Auth       map[string]any `json:"auth"`
				}
				if err := json.UnmarshalRead(r.Body, &body); err != nil {
					t.Error(err)
				}
				if body.Username != "g" || body.GuestToken != "g" {
					t.Error("missing original guest identity")
				}
				if body.Auth == nil {
					w.WriteHeader(401)
					io.WriteString(w, `{"session":"s","flows":[{"stages":["`+stage+`"]}]}`)
					return
				}
				if body.Auth["type"] != stage || body.Auth["session"] != "s" || stage == "m.login.registration_token" && body.Auth["token"] != "test" {
					t.Error("bad auth stage")
				}
				io.WriteString(w, `{"user_id":"`+fullID+`","access_token":"full","device_id":"F"}`)
			}))
			defer srv.Close()
			d := accountTestDirs(t)
			ctx := t.Context()
			keys := &secretstoretest.Faulty{}
			open := func() *AccountManager {
				return NewAccountManager(d, configtest.OpenPrefsStore(t, d), zerolog.Nop(), keys)
			}
			m := open()
			defer func() { m.FlushAndStop() }()
			session, err := m.BeginAddAccount(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s := session.Service
			s.onSessionReload = nil
			if err = s.RegisterGuest(ctx, srv.URL); err != nil {
				t.Fatal(err)
			}
			if _, err = m.CommitPendingAccount(); err != nil {
				t.Fatal(err)
			}
			check := func(guest bool, user string) {
				t.Helper()
				reg, _, err := config.LoadAccountRegistry(ctx, m.globalPrefs.DB(), d.Config, nil)
				if err != nil || len(reg.Accounts) != 1 || reg.Accounts[0].UserID != user || reg.Accounts[0].IsGuest != guest || m.Summaries()[0].IsGuest != guest {
					t.Fatalf("registry %+v %v", reg, err)
				}
			}
			check(true, "@g:test")
			if stage == "m.login.dummy" {
				m.FlushAndStop()
				m = open()
				if err := m.LoadLocal(ctx); err != nil {
					t.Fatal(err)
				}
				check(true, "@g:test")
				s = m.ActiveSession().Service
				s.onSessionReload = nil
			}
			if uploaded.Load() {
				t.Fatal("guest uploaded keys")
			}
			req := RegisterRequest{Username: "full", Password: "test"}
			err = s.UpgradeGuest(ctx, req)
			if stage != "m.login.dummy" {
				var need *RegisterUIARequiredError
				if !errors.As(err, &need) {
					t.Fatal(err)
				}
				req.Auth = need.Answer("test")
				err = s.UpgradeGuest(ctx, req)
			}
			if err != nil {
				t.Fatal(err)
			}
			check(false, fullID)
			if !uploaded.Load() || s.IsGuest() {
				t.Fatalf("upgrade incomplete: %v", err)
			}
		})
	}
}
