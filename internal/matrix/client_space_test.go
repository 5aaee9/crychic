// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// The hierarchy keeps which space lists which child, so rooms below an
// unjoined sub-space can be placed under it.
func TestFetchSpaceHierarchyPagesAndKeepsChildren(t *testing.T) {
	t.Parallel()
	const (
		root  = id.RoomID("!root:example.org")
		guild = id.RoomID("!guild:example.org")
		lobby = id.RoomID("!lobby:example.org")
		quest = id.RoomID("!quest:example.org")
		gone  = id.RoomID("!gone:example.org")
	)
	pages := map[string]string{
		"": `{"next_batch":"p2","rooms":[
			{"room_id":"!root:example.org","room_type":"m.space","num_joined_members":2,"children_state":[
				{"type":"m.space.child","state_key":"!lobby:example.org","content":{"via":["example.org"],"order":"b"}},
				{"type":"m.space.child","state_key":"!guild:example.org","content":{"via":["guild.example.org"],"order":"a"}},
				{"type":"m.space.child","state_key":"!gone:example.org","content":{}}
			]},
			{"room_id":"!lobby:example.org","name":"Lobby","num_joined_members":2,"children_state":[]}
		]}`,
		"p2": `{"rooms":[
			{"room_id":"!guild:example.org","name":"Guild","room_type":"m.space","num_joined_members":1,"children_state":[
				{"type":"m.space.child","state_key":"!quest:example.org","content":{"via":["quest.example.org"]}}
			]},
			{"room_id":"!quest:example.org","name":"Quest","num_joined_members":1,"children_state":[]}
		]}`,
	}
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(pages[r.URL.Query().Get("from")]))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}

	var got []state.SpaceHierarchy
	fetchSpaceHierarchy(cli, root, func(h state.SpaceHierarchy) { got = append(got, h) })

	if want := []string{"limit=100", "from=p2&limit=100"}; !slices.Equal(requests, want) {
		t.Fatalf("requests = %q, want %q", requests, want)
	}
	if len(got) != 2 {
		t.Fatalf("pages handed on = %d, want 2", len(got))
	}
	if len(got[0].Rooms) != 1 || got[0].Rooms[0].ID != lobby {
		t.Fatalf("first page rooms = %+v", got[0].Rooms)
	}
	h := got[1]
	var ids []id.RoomID
	for _, r := range h.Rooms {
		ids = append(ids, r.ID)
	}
	if want := []id.RoomID{lobby, guild, quest}; !slices.Equal(ids, want) {
		t.Fatalf("rooms = %v, want %v", ids, want)
	}
	if want := []id.RoomID{lobby, guild}; !slices.Equal(h.Children[root], want) {
		t.Fatalf("root children = %v, want %v", h.Children[root], want)
	}
	if want := []id.RoomID{quest}; !slices.Equal(h.Children[guild], want) {
		t.Fatalf("guild children = %v, want %v", h.Children[guild], want)
	}
	if _, ok := h.Children[lobby]; ok {
		t.Fatal("a room without children has a children entry")
	}
	if h.Orders[root][guild] != "a" || h.Orders[root][lobby] != "b" || len(h.Orders[guild]) != 0 {
		t.Fatalf("orders = %v", h.Orders)
	}
	if h.Rooms[2].Via[0] != "quest.example.org" || !h.Rooms[1].IsSpace {
		t.Fatalf("quest via = %v, guild space = %v", h.Rooms[2].Via, h.Rooms[1].IsSpace)
	}
	if slices.Contains(h.Children[root], gone) {
		t.Fatal("a child event without via servers is kept")
	}
}
