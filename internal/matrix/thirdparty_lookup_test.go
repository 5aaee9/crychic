// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"

	"crychic/internal/state"
)

func TestLookupFields(t *testing.T) {
	t.Parallel()
	types := map[string]thirdPartyFieldType{
		"domain":  {Regexp: `[a-z.]+`},
		"channel": {Regexp: `#[^\s]+`},
		"nick":    {Regexp: `[^\s#]+`},
	}
	fields, field := lookupFields([]string{"domain", "channel"}, types, map[string]string{"domain": "irc.libera.chat"}, "#matrix", false)
	if field != "channel" || fields["domain"] != "irc.libera.chat" || fields["channel"] != "#matrix" {
		t.Fatalf("fields = %v, %q", fields, field)
	}
	if fields, _ := lookupFields([]string{"domain", "channel"}, types, nil, "matrix room", false); fields != nil {
		t.Fatalf("a query no field accepts must not be looked up: %v", fields)
	}
	if _, field := lookupFields([]string{"name"}, nil, nil, "anything", false); field != "name" {
		t.Fatalf("a field without a pattern takes the query, got %q", field)
	}
	if fields, _ := lookupFields([]string{"name"}, nil, nil, "anything", true); fields != nil {
		t.Fatalf("strict lookups need a pattern: %v", fields)
	}
}

func TestSearchBridgedRooms(t *testing.T) {
	t.Parallel()
	var gotQuery string
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_matrix/client/v3/thirdparty/protocol/irc":
			_, _ = io.WriteString(w, `{"user_fields":["domain","nick"],"location_fields":["domain","channel"],
				"field_types":{"domain":{"regexp":"[a-z.]+","placeholder":"irc.example.org"},"channel":{"regexp":"#[^\\s]+","placeholder":"#foo"},"nick":{"regexp":"[^\\s]+","placeholder":"nick"}},
				"instances":[{"instance_id":"irc-libera","desc":"Libera","network_id":"libera","fields":{"domain":"irc.libera.chat"}}]}`)
		case "/_matrix/client/v3/thirdparty/location/irc":
			gotQuery = r.URL.RawQuery
			_, _ = io.WriteString(w, `[
				{"alias":"#irc_#matrix:example.org","protocol":"irc","fields":{"domain":"irc.libera.chat","channel":"#matrix"}},
				{"alias":"#irc_#matrix:example.org","protocol":"irc","fields":{}},
				{"alias":"#irc_#gone:example.org","protocol":"irc","fields":{}}
			]`)
		case "/_matrix/client/v3/directory/room/#irc_#matrix:example.org":
			_, _ = io.WriteString(w, `{"room_id":"!m:example.org","servers":["example.org"]}`)
		case "/_matrix/client/v3/directory/room/#irc_#gone:example.org":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"no room"}`)
		default:
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
	}, nil, func(s *state.Store) {
		s.Rooms["!m:example.org"] = &state.Room{ID: "!m:example.org"}
	})

	got, err := svc.SearchBridgedRooms(context.Background(), DirectoryNetworkFilter{Protocol: "irc", InstanceID: "irc-libera"}, "#matrix")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "channel=%23matrix&domain=irc.libera.chat" {
		t.Errorf("query = %q", gotQuery)
	}
	want := []DirectoryRoom{{RoomID: "!m:example.org", Alias: "#irc_#matrix:example.org", Name: "#irc_#matrix:example.org", Joined: true}}
	if !slices.Equal(got, want) {
		t.Fatalf("rooms = %+v", got)
	}

	// A query the bridge cannot take is never sent to it.
	got, err = svc.SearchBridgedRooms(context.Background(), DirectoryNetworkFilter{Protocol: "irc", InstanceID: "irc-libera"}, "matrix")
	if err != nil || len(got) != 0 {
		t.Fatalf("rooms = %+v, err = %v", got, err)
	}
}

func TestSearchBridgedRoomsUnsupported(t *testing.T) {
	t.Parallel()
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`)
	}, nil, nil)
	got, err := svc.SearchBridgedRooms(context.Background(), DirectoryNetworkFilter{Protocol: "irc", InstanceID: "x"}, "#a")
	if err != nil || len(got) != 0 {
		t.Fatalf("rooms = %+v, err = %v", got, err)
	}
	if got, err := svc.SearchBridgedRooms(context.Background(), DirectoryNetworkFilter{InstanceID: "x"}, "#a"); err != nil || got != nil {
		t.Fatalf("without a protocol nothing is asked: %+v, %v", got, err)
	}
}

func TestSearchBridgedUsers(t *testing.T) {
	t.Parallel()
	var asked []string
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_matrix/client/v3/thirdparty/protocols":
			_, _ = io.WriteString(w, `{
				"irc": {"user_fields":["domain","nick"],"location_fields":[],"field_types":{"domain":{"regexp":"[a-z.]+","placeholder":""},"nick":{"regexp":"[^\\s]+","placeholder":""}},
					"instances":[{"instance_id":"irc-libera","fields":{"domain":"irc.libera.chat"}},{"instance_id":"irc-oftc","fields":{"domain":"irc.oftc.net"}}]},
				"phone": {"user_fields":["number"],"location_fields":[],"field_types":{"number":{"regexp":"\\+[0-9]+","placeholder":""}},"instances":[]},
				"loose": {"user_fields":["name"],"location_fields":[],"field_types":{},"instances":[]}
			}`)
		case "/_matrix/client/v3/thirdparty/user/irc":
			asked = append(asked, r.URL.RawQuery)
			if r.URL.Query().Get("domain") == "irc.oftc.net" {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN","error":"bridge down"}`)
				return
			}
			_, _ = io.WriteString(w, `[
				{"userid":"@irc_alice:example.org","protocol":"irc","fields":{"domain":"irc.libera.chat","nick":"alice"}},
				{"userid":"@me:example.org","protocol":"irc","fields":{"nick":"me"}},
				{"userid":"@irc_alice:example.org","protocol":"irc","fields":{"nick":"alice"}}
			]`)
		default:
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
	}, nil, nil)

	got, err := svc.SearchBridgedUsers(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"domain=irc.libera.chat&nick=alice", "domain=irc.oftc.net&nick=alice"}) {
		t.Errorf("asked = %v", asked)
	}
	want := []DirectoryUser{{UserID: "@irc_alice:example.org", DisplayName: "alice"}}
	if !slices.Equal(got, want) {
		t.Fatalf("users = %+v", got)
	}
}
