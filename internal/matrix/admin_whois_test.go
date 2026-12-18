// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"maunium.net/go/mautrix"
)

func whoisServer(t *testing.T, status int, reply string) (*mautrix.Client, *string) {
	t.Helper()
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@admin:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli, &path
}

func TestAdminWhois(t *testing.T) {
	t.Parallel()
	cli, path := whoisServer(t, http.StatusOK, `{"user_id":"@bob:example.org","devices":{
		"OLD":{"sessions":[{"connections":[{"ip":"10.0.0.1","last_seen":1000,"user_agent":"a"}]}]},
		"NEW":{"sessions":[
			{"connections":[{"ip":"10.0.0.2","last_seen":2000,"user_agent":"b"}]},
			{"connections":[{"ip":"10.0.0.3","last_seen":5000,"user_agent":"c"},{"ip":"10.0.0.4","last_seen":3000}]}
		]},
		"IDLE":{}
	}}`)
	sessions, ok, err := adminWhois(context.Background(), cli, "@bob:example.org")
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if *path != "GET /_matrix/client/v3/admin/whois/@bob:example.org" {
		t.Fatalf("request = %s", *path)
	}
	want := []WhoisSession{
		{DeviceID: "NEW", IP: "10.0.0.3", LastSeen: time.UnixMilli(5000), UserAgent: "c"},
		{DeviceID: "OLD", IP: "10.0.0.1", LastSeen: time.UnixMilli(1000), UserAgent: "a"},
		{DeviceID: "IDLE"},
	}
	if len(sessions) != len(want) {
		t.Fatalf("sessions = %+v", sessions)
	}
	for i := range want {
		got := sessions[i]
		if got.DeviceID != want[i].DeviceID || got.IP != want[i].IP || !got.LastSeen.Equal(want[i].LastSeen) || got.UserAgent != want[i].UserAgent {
			t.Fatalf("session %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestAdminWhoisNotAdmin(t *testing.T) {
	t.Parallel()
	cli, _ := whoisServer(t, http.StatusForbidden, `{"errcode":"M_FORBIDDEN","error":"You are not a server admin"}`)
	if sessions, ok, err := adminWhois(context.Background(), cli, "@bob:example.org"); ok || err != nil || sessions != nil {
		t.Fatalf("sessions = %v, ok = %v, err = %v", sessions, ok, err)
	}
}
