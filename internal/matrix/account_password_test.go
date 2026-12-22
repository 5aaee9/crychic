// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"
)

func TestChangePasswordUIA(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()

	err := changePassword(ctx, cli, "@alice:example.org", "n3w", true, nil)
	var uiaErr *uia.RequiredError
	if !errors.As(err, &uiaErr) || uiaErr.Session != "S" || !uiaErr.PasswordFlow {
		t.Fatalf("first attempt = %#v", err)
	}
	if bodies[0]["new_password"] != "n3w" || bodies[0]["logout_devices"] != true {
		t.Fatalf("first body = %v", bodies[0])
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatalf("first attempt should not send auth: %v", bodies[0])
	}

	if err := changePassword(ctx, cli, "@alice:example.org", "n3w", false, &uia.Auth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if bodies[1]["logout_devices"] != false {
		t.Fatalf("logout_devices = %v, want false", bodies[1]["logout_devices"])
	}
	auth := bodies[1]["auth"].(map[string]any)
	if auth["type"] != "m.login.password" || auth["password"] != "right" || auth["session"] != "S" {
		t.Fatalf("auth = %v", auth)
	}
}

func TestChangePasswordWeak(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/account/password" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errcode":"M_WEAK_PASSWORD","error":"Password must be at least 10 characters"}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	err = changePassword(context.Background(), cli, "@alice:example.org", "short", true, &uia.Auth{Session: "S", Password: "right"})
	var weak *uia.WeakPasswordError
	if !errors.As(err, &weak) || weak.Reason != "Password must be at least 10 characters" {
		t.Fatalf("err = %#v", err)
	}
}
