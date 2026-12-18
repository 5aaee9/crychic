// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"maunium.net/go/mautrix"
)

func pushersServer(t *testing.T, list string, bodies *[]map[string]any) *mautrix.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /_matrix/client/v3/pushers":
			_, _ = w.Write([]byte(list))
		case "POST /_matrix/client/v3/pushers/set":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			*bodies = append(*bodies, body)
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestEmailNotificationAddresses(t *testing.T) {
	t.Parallel()
	cli := pushersServer(t, `{"pushers":[
		{"kind":"email","app_id":"m.email","pushkey":"alice@example.org","data":{},"lang":"en","app_display_name":"","device_display_name":""},
		{"kind":"http","app_id":"im.example.app","pushkey":"tok","data":{"url":"https://push.example.org"},"lang":"en","app_display_name":"","device_display_name":""}
	]}`, nil)
	got, err := emailNotificationAddresses(context.Background(), cli)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"alice@example.org"}) {
		t.Fatalf("addresses = %v", got)
	}
}

func TestSetEmailNotifications(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := pushersServer(t, `{"pushers":[]}`, &bodies)
	ctx := context.Background()
	if err := setEmailNotifications(ctx, cli, "alice@example.org", true, "zh-Hans"); err != nil {
		t.Fatal(err)
	}
	if err := setEmailNotifications(ctx, cli, "alice@example.org", false, ""); err != nil {
		t.Fatal(err)
	}
	on, off := bodies[0], bodies[1]
	if on["kind"] != "email" || on["app_id"] != "m.email" || on["pushkey"] != "alice@example.org" ||
		on["lang"] != "zh-Hans" || on["append"] != true || on["device_display_name"] != "alice@example.org" {
		t.Fatalf("enable body = %v", on)
	}
	if data, _ := on["data"].(map[string]any); data["brand"] != "Crychic" {
		t.Fatalf("enable data = %v", on["data"])
	}
	if kind, ok := off["kind"]; !ok || kind != nil || off["app_id"] != "m.email" || off["pushkey"] != "alice@example.org" {
		t.Fatalf("disable body = %v, want kind null", off)
	}
}
