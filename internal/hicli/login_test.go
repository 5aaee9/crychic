// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"

	"crychic/internal/hicli/database"
)

func newUnauthenticatedTestClient(t *testing.T) *HiClient {
	t.Helper()
	sqlDB, err := sqlite.Open("file:"+filepath.Join(t.TempDir(), "hicli.db"), database.SearchTextFunction())
	if err != nil {
		t.Fatal(err)
	}
	db, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	client := New(db, nil, zerolog.Nop(), make([]byte, 32), func(any) {})
	if err := client.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := client.CryptoStore.DB.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	return client
}

func TestCompleteRegisterResolvesMissingDeviceID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_matrix/client/versions":
			_, _ = w.Write([]byte(`{"versions":["v1.1","v1.11"]}`))
		case r.URL.Path == "/_matrix/client/v3/account/whoami":
			if r.Header.Get("Authorization") != "Bearer reg-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"user_id":   "@alice:example.org",
				"device_id": "WHOAMIDEV",
			})
		case r.URL.Path == "/_matrix/client/v3/keys/upload":
			_, _ = w.Write([]byte(`{"one_time_key_counts":{"signed_curve25519":50}}`))
		case r.URL.Path == "/_matrix/client/v3/keys/query":
			_, _ = w.Write([]byte(`{"device_keys":{},"master_keys":{},"self_signing_keys":{},"user_signing_keys":{}}`))
		case strings.Contains(r.URL.Path, "/account_data/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"Not found"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := newUnauthenticatedTestClient(t)
	if err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{UserID: "@alice:example.org"}); err == nil {
		t.Fatal("expected error for missing access token")
	}

	err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{
		UserID:      "@alice:example.org",
		AccessToken: "reg-tok",
	})
	if err != nil {
		t.Fatalf("CompleteRegister: %v", err)
	}
	if !client.IsLoggedIn() || client.Account.DeviceID != "WHOAMIDEV" || client.Client.DeviceID != "WHOAMIDEV" {
		t.Fatalf("account = %+v, want device WHOAMIDEV", client.Account)
	}
	if !client.VerificationState.StateChecked || client.VerificationState.IsVerified {
		t.Fatalf("verification state = %+v, want StateChecked=true IsVerified=false", client.VerificationState)
	}
	if err := client.CompleteRegister(t.Context(), srv.URL, &mautrix.RespRegister{
		UserID:      "@bob:example.org",
		DeviceID:    "DEV2",
		AccessToken: "tok2",
	}); err == nil {
		t.Fatal("expected error when already logged in")
	}
}
