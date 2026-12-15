// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"maunium.net/go/mautrix"
)

func TestFetchServerNotifications(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/_matrix/client/v3/notifications" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"next_token":"t2","notifications":[
			{"actions":["notify"],"read":false,"room_id":"!a:example.org","ts":2,"event":{"event_id":"$2","type":"m.room.message","sender":"@bob:example.org","origin_server_ts":2,"content":{"msgtype":"m.text","body":"hi"}}},
			{"actions":["notify"],"read":true,"room_id":"!b:example.org","ts":1,"event":{"event_id":"$1","room_id":"!b:example.org","type":"m.room.message","sender":"@bob:example.org","origin_server_ts":1,"content":{"msgtype":"m.text","body":"yo"}}},
			{"actions":[],"read":true,"room_id":"!c:example.org","ts":0}
		]}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	evts, next, err := fetchServerNotifications(context.Background(), cli, "t1", 20, true)
	if err != nil {
		t.Fatal(err)
	}
	if query != "from=t1&limit=20&only=highlight" {
		t.Fatalf("query = %q", query)
	}
	if next != "t2" || len(evts) != 2 {
		t.Fatalf("next = %q, events = %d", next, len(evts))
	}
	if evts[0].ID != "$2" || evts[0].RoomID != "!a:example.org" || evts[1].RoomID != "!b:example.org" {
		t.Fatalf("events = %+v, %+v", evts[0], evts[1])
	}
}

func TestFetchServerNotificationsRepeatedToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"next_token":"same","notifications":[]}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	if _, next, err := fetchServerNotifications(context.Background(), cli, "same", 0, false); err != nil || next != "" {
		t.Fatalf("next = %q, err = %v", next, err)
	}
}
