// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

const (
	reloginUser   = id.UserID("@test:example.org")
	reloginDevice = id.DeviceID("OLDDEVICE")
)

type reloginServer struct {
	device     atomic.Value // id.DeviceID whoami reports for the new token
	loginBody  atomic.Value // map[string]any
	loggedOut  atomic.Bool
	newSession string
}

func (s *reloginServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/login"):
		var body map[string]any
		_ = json.UnmarshalRead(r.Body, &body)
		s.loginBody.Store(body)
		_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
			"user_id": reloginUser, "device_id": s.device.Load(), "access_token": s.newSession,
		})
	case strings.HasSuffix(r.URL.Path, "/account/whoami"):
		if r.Header.Get("Authorization") != "Bearer "+s.newSession {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_TOKEN","error":"Invalid access token"}`))
			return
		}
		_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"user_id": reloginUser, "device_id": s.device.Load()})
	case strings.HasSuffix(r.URL.Path, "/logout"):
		s.loggedOut.Store(true)
		_, _ = w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

func newReloginTestClient(t *testing.T) (*HiClient, *reloginServer) {
	t.Helper()
	srv := &reloginServer{newSession: "fresh-token"}
	srv.device.Store(reloginDevice)
	client := newSyncTestClient(t, srv.handle)
	acc := &database.Account{
		UserID:        reloginUser,
		DeviceID:      reloginDevice,
		AccessToken:   "dead-token",
		HomeserverURL: client.Client.HomeserverURL.String(),
		NextBatch:     "s123",
	}
	if err := client.DB.Account.Put(t.Context(), acc); err != nil {
		t.Fatal(err)
	}
	client.Account = acc
	return client, srv
}

func TestReloginTokenKeepsSessionData(t *testing.T) {
	client, _ := newReloginTestClient(t)
	expiry := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	err := client.installReloginToken(t.Context(), ReloginToken{
		AccessToken: "fresh-token", RefreshToken: "refresh", ClientID: "client", Expiry: expiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := client.DB.Account.Get(t.Context(), reloginUser)
	if err != nil {
		t.Fatal(err)
	}
	if stored.AccessToken != "fresh-token" || stored.RefreshToken != "refresh" || stored.ClientID != "client" {
		t.Fatalf("stored session = %+v, want the new token", stored)
	}
	if stored.DeviceID != reloginDevice || stored.NextBatch != "s123" {
		t.Fatalf("stored session lost its device or sync position: %+v", stored)
	}
	if client.Client.AccessToken != "fresh-token" {
		t.Fatalf("client token = %q, want the new token", client.Client.AccessToken)
	}
}

func TestReloginRefusesOtherDevice(t *testing.T) {
	client, srv := newReloginTestClient(t)
	srv.device.Store(id.DeviceID("NEWDEVICE"))
	err := client.ReloginPassword(t.Context(), "hunter2")
	if !errors.Is(err, ErrReloginOtherDevice) {
		t.Fatalf("ReloginPassword() error = %v, want ErrReloginOtherDevice", err)
	}
	body, _ := srv.loginBody.Load().(map[string]any)
	if body["device_id"] != string(reloginDevice) {
		t.Fatalf("login asked for device %v, want %s", body["device_id"], reloginDevice)
	}
	if ident, _ := body["identifier"].(map[string]any); ident["user"] != string(reloginUser) {
		t.Fatalf("login identifier = %v, want %s", body["identifier"], reloginUser)
	}
	if !srv.loggedOut.Load() {
		t.Fatal("the session on the wrong device was not revoked")
	}
	stored, err := client.DB.Account.Get(t.Context(), reloginUser)
	if err != nil {
		t.Fatal(err)
	}
	if stored.AccessToken != "dead-token" || client.Account.AccessToken != "dead-token" {
		t.Fatal("a refused session replaced the stored token")
	}
}
