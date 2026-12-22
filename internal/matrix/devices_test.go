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

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// uiaServer answers delete_devices like a homeserver that wants a password,
// and records each request body.
func uiaServer(t *testing.T, bodies *[]map[string]any) *mautrix.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		auth, _ := body["auth"].(map[string]any)
		switch {
		case auth == nil:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]},{"stages":["m.login.sso"]}],"params":{}}`))
		case auth["password"] == "right":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{},"errcode":"M_FORBIDDEN","error":"Invalid password"}`))
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestDeleteDevicesUIA(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()
	devices := []id.DeviceID{"A", "B"}

	err := deleteDevices(ctx, cli, "@alice:example.org", devices, nil)
	var uiaErr *uia.RequiredError
	if !errors.As(err, &uiaErr) || uiaErr.Session != "S" || !uiaErr.PasswordFlow || uiaErr.NextStage != mautrix.AuthTypePassword || uiaErr.Rejected {
		t.Fatalf("first attempt = %#v", err)
	}

	err = deleteDevices(ctx, cli, "@alice:example.org", devices, &uia.Auth{Session: "S", Password: "wrong"})
	if !errors.As(err, &uiaErr) || !uiaErr.Rejected {
		t.Fatalf("wrong password = %#v", err)
	}

	if err = deleteDevices(ctx, cli, "@alice:example.org", devices, &uia.Auth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("right password: %v", err)
	}
	auth := bodies[2]["auth"].(map[string]any)
	ident := auth["identifier"].(map[string]any)
	if auth["type"] != "m.login.password" || auth["session"] != "S" || ident["type"] != "m.id.user" || ident["user"] != "@alice:example.org" {
		t.Fatalf("password auth = %v", auth)
	}
	if got := bodies[2]["devices"].([]any); len(got) != 2 || got[0] != "A" {
		t.Fatalf("devices = %v", got)
	}
}
