// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

var accountDataSpaceOrderStable = event.Type{Type: "m.space_order", Class: event.AccountDataEventType}

func TestParseSpaceOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw   string
		order string
		ok    bool
	}{
		{raw: `{"order":"a"}`, order: "a", ok: true},
		{raw: `{"order":"a","future":true}`, order: "a", ok: true},
		{raw: `{"order":" "}`, order: " ", ok: true},
		{raw: `{"order":"` + strings.Repeat("~", 50) + `"}`, order: strings.Repeat("~", 50), ok: true},
		{raw: `{"order":"` + strings.Repeat("~", 51) + `"}`},
		{raw: `{"order":""}`},
		{raw: `{"order":"\u001f"}`},
		{raw: `{"order":"\u007f"}`},
		{raw: `{"order":"é"}`},
		{raw: `{"order":5}`},
		{raw: `{"order":null}`},
		{raw: `{"order":["a"]}`},
		{raw: `{}`},
		{raw: ``},
		{raw: `null`},
		{raw: `"a"`},
		{raw: `not json`},
	}
	for _, tt := range tests {
		order, ok := parseSpaceOrder([]byte(tt.raw))
		if order != tt.order || ok != tt.ok {
			t.Errorf("parseSpaceOrder(%s) = %q, %v; want %q, %v", tt.raw, order, ok, tt.order, tt.ok)
		}
	}
}

func TestBuildSpaceOrderKeepsOtherFields(t *testing.T) {
	t.Parallel()
	got, _ := json.Marshal(buildSpaceOrder([]byte(`{"order":"a","future":{"n":1}}`), "b"), json.Deterministic(true))
	if string(got) != `{"future":{"n":1},"order":"b"}` {
		t.Fatalf("got %s", got)
	}
	for _, existing := range []string{``, `null`, `[]`, `not json`} {
		got, _ := json.Marshal(buildSpaceOrder([]byte(existing), "c"))
		if string(got) != `{"order":"c"}` {
			t.Errorf("from %q got %s", existing, got)
		}
	}
}

func spaceMeta(roomID id.RoomID, name string) *database.Room {
	return &database.Room{ID: roomID, Name: &name, CreationContent: &event.CreateEventContent{Type: event.RoomTypeSpace}}
}

func roomOrder(svc *Service, roomID id.RoomID) (order string, has bool) {
	svc.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			order, has = r.SpaceOrder, r.HasSpaceOrder
		}
	})
	return order, has
}

func railSpaceIDs(svc *Service) []id.RoomID {
	var ids []id.RoomID
	svc.store.WithRLock(func(st *state.Store) {
		for _, sp := range st.Spaces {
			if sp.Kind == state.SpaceMatrix {
				ids = append(ids, sp.ID)
			}
		}
	})
	return ids
}

func TestSpaceOrderSync(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	const (
		sp1 = id.RoomID("!one:example.org")
		sp2 = id.RoomID("!two:example.org")
	)
	syncRoom := func(roomID id.RoomID, meta *database.Room, ad map[event.Type]string) {
		sr := &jsoncmd.SyncRoom{Meta: meta}
		if ad != nil {
			sr.AccountData = make(map[event.Type]*database.AccountData)
			for typ, raw := range ad {
				sr.AccountData[typ] = &database.AccountData{RoomID: roomID, Type: typ.Type, Content: jsontext.Value(raw)}
			}
		}
		svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{roomID: sr}})
	}
	check := func(roomID id.RoomID, wantOrder string, wantHas bool) {
		t.Helper()
		if order, has := roomOrder(svc, roomID); order != wantOrder || has != wantHas {
			t.Fatalf("%s order = %q, %v; want %q, %v", roomID, order, has, wantOrder, wantHas)
		}
	}

	syncRoom(sp1, spaceMeta(sp1, "One"), nil)
	syncRoom(sp2, spaceMeta(sp2, "Two"), nil)
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{sp1, sp2}) {
		t.Fatalf("rail = %v", got)
	}

	syncRoom(sp2, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"m"}`})
	check(sp2, "m", true)
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{sp2, sp1}) {
		t.Fatalf("rail after ordering Two = %v", got)
	}

	// A later room update without account data keeps the order.
	syncRoom(sp2, spaceMeta(sp2, "Two renamed"), nil)
	check(sp2, "m", true)

	// The stable event wins while valid, and the unstable one returns when it is not.
	syncRoom(sp2, nil, map[event.Type]string{accountDataSpaceOrderStable: `{"order":"a"}`})
	check(sp2, "a", true)
	syncRoom(sp2, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"z"}`})
	check(sp2, "a", true)
	syncRoom(sp2, nil, map[event.Type]string{accountDataSpaceOrderStable: `{"order":5}`})
	check(sp2, "z", true)
	// Empty or invalid content clears that type's order rather than keeping the old one.
	syncRoom(sp2, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{}`})
	check(sp2, "", false)
	syncRoom(sp2, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"k"}`, accountDataSpaceOrderStable: `{"order":"b"}`})
	check(sp2, "b", true)
	syncRoom(sp2, nil, map[event.Type]string{accountDataSpaceOrderStable: `{"order":"` + strings.Repeat("x", 51) + `"}`})
	check(sp2, "k", true)
	syncRoom(sp2, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"\u0001"}`})
	check(sp2, "", false)

	// An order synced before the room itself applies once the room arrives.
	const late = id.RoomID("!late:example.org")
	syncRoom(late, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"0"}`})
	syncRoom(late, spaceMeta(late, "Late"), nil)
	check(late, "0", true)
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{late, sp1, sp2}) {
		t.Fatalf("rail = %v", got)
	}

	svc.applySyncComplete(&jsoncmd.SyncComplete{LeftRooms: []id.RoomID{late}})
	svc.store.WithRLock(func(*state.Store) {
		if _, ok := svc.spaceOrders[late]; ok {
			t.Fatal("left space kept its order")
		}
	})
	// Rejoining does not bring back the order of the left room.
	syncRoom(late, spaceMeta(late, "Late"), nil)
	check(late, "", false)

	syncRoom(sp1, nil, map[event.Type]string{event.AccountDataSpaceOrder: `{"order":"q"}`})
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	svc.store.WithRLock(func(*state.Store) {
		if len(svc.spaceOrders) != 0 {
			t.Fatalf("orders after clear state = %v", svc.spaceOrders)
		}
	})
	syncRoom(sp1, spaceMeta(sp1, "One"), nil)
	check(sp1, "", false)
}

// spaceOrderServer serves room account data from memory.
type spaceOrderServer struct {
	mu      sync.Mutex
	stored  map[id.RoomID]string
	puts    []id.RoomID
	failPut map[id.RoomID]bool
}

func (s *spaceOrderServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/_matrix/client/v3/user/" + string(inviteSelf) + "/rooms/"
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	roomID, typ, ok2 := strings.Cut(rest, "/account_data/")
	if !ok || !ok2 || typ != event.AccountDataSpaceOrder.Type {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errcode":"M_UNRECOGNIZED"}`)
		return
	}
	rid := id.RoomID(roomID)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		body, ok := s.stored[rid]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
			return
		}
		_, _ = io.WriteString(w, body)
	case http.MethodPut:
		s.puts = append(s.puts, rid)
		if s.failPut[rid] {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN"}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.stored[rid] = string(body)
		_, _ = io.WriteString(w, "{}")
	}
}

func newSpaceOrderService(t *testing.T, srv *spaceOrderServer, spaces map[id.RoomID]string) (*Service, *int) {
	t.Helper()
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	cli, err := mautrix.NewClient(hs.URL, inviteSelf, "token")
	if err != nil {
		t.Fatal(err)
	}
	notified := 0
	svc := &Service{store: state.NewStore(), client: &hicli.HiClient{Client: cli}, onChange: func() { notified++ }}
	svc.store.WithLock(func(st *state.Store) {
		for rid, order := range spaces {
			st.Rooms[rid] = &state.Room{ID: rid, Name: string(rid), IsSpace: true}
			if order != "" {
				raw := `{"order":"` + order + `"}`
				srv.stored[rid] = raw
				svc.applySpaceOrderLocked(st, rid, map[event.Type]*database.AccountData{
					event.AccountDataSpaceOrder: {Content: jsontext.Value(raw)},
				})
			}
		}
		st.RebuildSpacesLocked()
	})
	return svc, &notified
}

// assertMatchesServer checks every space shows the order the server holds.
func assertMatchesServer(t *testing.T, svc *Service, srv *spaceOrderServer) {
	t.Helper()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	svc.store.WithRLock(func(st *state.Store) {
		for rid, r := range st.Rooms {
			order, ok := parseSpaceOrder([]byte(srv.stored[rid]))
			if r.SpaceOrder != order || r.HasSpaceOrder != ok {
				t.Errorf("%s shows %q/%v, server has %q/%v", rid, r.SpaceOrder, r.HasSpaceOrder, order, ok)
			}
		}
	})
}

func TestReorderTopLevelSpace(t *testing.T) {
	t.Parallel()
	const (
		a = id.RoomID("!a:example.org")
		b = id.RoomID("!b:example.org")
		c = id.RoomID("!c:example.org")
		d = id.RoomID("!d:example.org")
	)
	srv := &spaceOrderServer{stored: make(map[id.RoomID]string)}
	svc, notified := newSpaceOrderService(t, srv, map[id.RoomID]string{a: "B", b: "D", c: "F", d: ""})
	srv.stored[c] = `{"order":"F","future":{"kept":true}}`
	ctx := context.Background()

	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{a, b, c, d}) {
		t.Fatalf("rail = %v", got)
	}
	if err := svc.ReorderTopLevelSpace(ctx, b, 1); err != nil || len(srv.puts) != 0 || *notified != 0 {
		t.Fatalf("no-op move: err=%v puts=%v notified=%d", err, srv.puts, *notified)
	}
	for _, bad := range []struct {
		space id.RoomID
		to    int
	}{{"!missing:example.org", 0}, {a, -1}, {a, 4}} {
		if err := svc.ReorderTopLevelSpace(ctx, bad.space, bad.to); err == nil {
			t.Errorf("move %v succeeded", bad)
		}
	}

	// Between two ordered spaces only the moved one is written.
	if err := svc.ReorderTopLevelSpace(ctx, c, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(srv.puts, []id.RoomID{c}) {
		t.Fatalf("puts = %v, want only %s", srv.puts, c)
	}
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{c, a, b, d}) {
		t.Fatalf("rail = %v", got)
	}
	var content map[string]jsontext.Value
	if err := json.Unmarshal([]byte(srv.stored[c]), &content); err != nil || string(content["future"]) != `{"kept":true}` {
		t.Fatalf("stored = %s, want the unknown field kept", srv.stored[c])
	}
	assertMatchesServer(t, svc, srv)
	if *notified == 0 {
		t.Fatal("rail was not refreshed")
	}

	// Below the unordered space it takes an order too.
	srv.puts = nil
	if err := svc.ReorderTopLevelSpace(ctx, c, 3); err != nil {
		t.Fatal(err)
	}
	slices.Sort(srv.puts)
	if !slices.Equal(srv.puts, []id.RoomID{c, d}) {
		t.Fatalf("puts = %v, want %s and %s", srv.puts, c, d)
	}
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{a, b, d, c}) {
		t.Fatalf("rail = %v", got)
	}
	assertMatchesServer(t, svc, srv)
}

func TestReorderTopLevelSpaceRollsBack(t *testing.T) {
	t.Parallel()
	const (
		a = id.RoomID("!a:example.org")
		b = id.RoomID("!b:example.org")
		c = id.RoomID("!c:example.org")
		d = id.RoomID("!d:example.org")
	)
	ctx := context.Background()

	// A single failed write leaves the rail as it was.
	srv := &spaceOrderServer{stored: make(map[id.RoomID]string), failPut: map[id.RoomID]bool{c: true}}
	svc, _ := newSpaceOrderService(t, srv, map[id.RoomID]string{a: "B", b: "D", c: "F"})
	if err := svc.ReorderTopLevelSpace(ctx, c, 0); err == nil {
		t.Fatal("expected the failed write to be reported")
	}
	if got := railSpaceIDs(svc); !slices.Equal(got, []id.RoomID{a, b, c}) {
		t.Fatalf("rail after failure = %v, want the original order", got)
	}
	assertMatchesServer(t, svc, srv)

	// With several writes, those the server took stay and the rest roll back.
	// A first run finds the write order, so the second can fail its second write.
	probe := &spaceOrderServer{stored: make(map[id.RoomID]string)}
	probeSvc, _ := newSpaceOrderService(t, probe, map[id.RoomID]string{a: "", b: "", c: "", d: ""})
	if err := probeSvc.ReorderTopLevelSpace(ctx, a, 3); err != nil {
		t.Fatal(err)
	}
	firstPuts := probe.puts
	if len(firstPuts) != 4 {
		t.Fatalf("probe puts = %v, want all four spaces", firstPuts)
	}
	srv = &spaceOrderServer{stored: make(map[id.RoomID]string), failPut: map[id.RoomID]bool{firstPuts[1]: true}}
	svc, _ = newSpaceOrderService(t, srv, map[id.RoomID]string{a: "", b: "", c: "", d: ""})
	if err := svc.ReorderTopLevelSpace(ctx, a, 3); err == nil {
		t.Fatal("expected an error")
	}
	if len(srv.puts) != 2 {
		t.Fatalf("puts = %v, want the writes to stop at the failure", srv.puts)
	}
	assertMatchesServer(t, svc, srv)
	if order, has := roomOrder(svc, firstPuts[0]); !has || order == "" {
		t.Fatalf("accepted write was rolled back: %q %v", order, has)
	}
	for _, rid := range firstPuts[1:] {
		if _, has := roomOrder(svc, rid); has {
			t.Fatalf("%s kept an order the server never took", rid)
		}
	}

	// A sync that replaced the optimistic order is not undone.
	srv = &spaceOrderServer{stored: make(map[id.RoomID]string), failPut: map[id.RoomID]bool{c: true}}
	svc, _ = newSpaceOrderService(t, srv, map[id.RoomID]string{a: "B", b: "D", c: "F"})
	svc.undoSpaceOrders([]spaceOrderUndo{{roomID: c, prev: spaceOrderPrefs{"org.matrix.msc3230.space_order": "F"}, written: "A"}})
	if order, _ := roomOrder(svc, c); order != "F" {
		t.Fatalf("undo of a write that was replaced changed the order to %q", order)
	}

	if err := (&Service{}).ReorderTopLevelSpace(ctx, a, 0); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("without a client: %v", err)
	}
}
