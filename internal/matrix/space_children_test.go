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
	"slices"
	"strings"
	"sync"
	"testing"

	"crychic/internal/hicli/database"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	testSpace = id.RoomID("!space:example.org")
	testChild = id.RoomID("!child:example.org")
)

// spaceTestServer records createRoom bodies and state events sent to it.
type spaceTestServer struct {
	mu          sync.Mutex
	creates     []map[string]jsontext.Value
	stateEvents []string
	stateBodies []map[string]jsontext.Value
	failState   bool
}

func (h *spaceTestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	var body map[string]jsontext.Value
	_ = json.UnmarshalRead(r.Body, &body)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/_matrix/client/v3/createRoom":
		h.creates = append(h.creates, body)
		io.WriteString(w, `{"room_id":"!created:example.org"}`)
	case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/"):
		h.stateEvents = append(h.stateEvents, r.URL.EscapedPath())
		h.stateBodies = append(h.stateBodies, body)
		if h.failState {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"no"}`)
			return
		}
		io.WriteString(w, `{"event_id":"$state"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"errcode":"M_UNRECOGNIZED"}`)
	}
}

func newSpaceTestService(t *testing.T, hs *spaceTestServer, level int) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[testSpace] = &state.Room{ID: testSpace, IsSpace: true}
		st.Rooms[testChild] = &state.Room{ID: testChild}
	})
	svc.mu.Lock()
	svc.roomState.SetPowerLevels(testSpace, &event.PowerLevelsEventContent{
		Users:  map[id.UserID]int{inviteSelf: level},
		Events: map[string]int{event.StateSpaceChild.Type: 50},
	}, false)
	svc.mu.Unlock()
	return svc
}

type initialStateEvent struct {
	Type     string         `json:"type"`
	StateKey *string        `json:"state_key"`
	Content  jsontext.Value `json:"content"`
}

func initialStateOf(t *testing.T, request map[string]jsontext.Value) map[string]initialStateEvent {
	t.Helper()
	var events []initialStateEvent
	if raw := request["initial_state"]; raw != nil {
		if err := json.Unmarshal(raw, &events); err != nil {
			t.Fatal(err)
		}
	}
	out := make(map[string]initialStateEvent, len(events))
	for _, evt := range events {
		if evt.StateKey == nil {
			t.Fatalf("%s without state key", evt.Type)
		}
		out[evt.Type+"|"+*evt.StateKey] = evt
	}
	if len(out) != len(events) {
		t.Fatalf("duplicate initial state: %+v", events)
	}
	return out
}

func TestCreateRoomInSpace(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name          string
		options       CreateRoomOptions
		wantJoinRules bool
	}{
		{"members", CreateRoomOptions{Name: "General", Encrypted: true, Parent: testSpace}, true},
		{"public", CreateRoomOptions{Name: "General", Public: true, Parent: testSpace}, false},
		{"subspace", CreateRoomOptions{Name: "Team", Space: true, Parent: testSpace}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			hs := &spaceTestServer{}
			svc := newSpaceTestService(t, hs, 50)
			roomID, err := svc.CreateRoom(context.Background(), test.options)
			if err != nil || roomID != "!created:example.org" {
				t.Fatalf("CreateRoom = %q, %v", roomID, err)
			}
			if len(hs.creates) != 1 {
				t.Fatalf("creates=%d", len(hs.creates))
			}
			initial := initialStateOf(t, hs.creates[0])
			parent, ok := initial["m.space.parent|"+string(testSpace)]
			if !ok || string(parent.Content) != `{"via":["example.org"],"canonical":true}` {
				t.Fatalf("parent event = %+v", parent)
			}
			joinRules, ok := initial["m.room.join_rules|"]
			if ok != test.wantJoinRules {
				t.Fatalf("join rules present=%v, want %v", ok, test.wantJoinRules)
			}
			if ok && string(joinRules.Content) != `{"join_rule":"restricted","allow":[{"room_id":"!space:example.org","type":"m.room_membership"}]}` {
				t.Fatalf("join rules = %s", joinRules.Content)
			}
			if _, ok := initial["m.room.encryption|"]; ok != test.options.Encrypted {
				t.Fatalf("encryption present=%v", ok)
			}
			wantPath := "/_matrix/client/v3/rooms/%21space:example.org/state/m.space.child/%21created:example.org"
			if len(hs.stateEvents) != 1 || hs.stateEvents[0] != wantPath {
				t.Fatalf("state events = %v", hs.stateEvents)
			}
			if string(hs.stateBodies[0]["via"]) != `["example.org"]` || len(hs.stateBodies[0]) != 1 {
				t.Fatalf("child content = %v", hs.stateBodies[0])
			}
		})
	}
}

func TestCreateRoomInSpaceRefusals(t *testing.T) {
	t.Parallel()
	t.Run("no permission", func(t *testing.T) {
		hs := &spaceTestServer{}
		svc := newSpaceTestService(t, hs, 0)
		if _, err := svc.CreateRoom(context.Background(), CreateRoomOptions{Name: "General", Parent: testSpace}); !errors.Is(err, ErrSpaceChildForbidden) {
			t.Fatalf("error = %v", err)
		}
		if len(hs.creates) != 0 {
			t.Fatal("room created without permission to add it")
		}
	})
	t.Run("link fails", func(t *testing.T) {
		hs := &spaceTestServer{failState: true}
		svc := newSpaceTestService(t, hs, 50)
		roomID, err := svc.CreateRoom(context.Background(), CreateRoomOptions{Name: "General", Parent: testSpace})
		if roomID != "!created:example.org" || !errors.Is(err, ErrAddToSpaceFailed) || errors.Is(err, ErrRoomCreationUncertain) {
			t.Fatalf("CreateRoom = %q, %v", roomID, err)
		}
	})
}

func TestAddSpaceChild(t *testing.T) {
	t.Parallel()
	hs := &spaceTestServer{}
	svc := newSpaceTestService(t, hs, 50)
	if !svc.CanEditSpaceChildren(context.Background(), testSpace) {
		t.Fatal("CanEditSpaceChildren = false")
	}
	if err := svc.AddSpaceChild(context.Background(), testSpace, testChild, false); err != nil {
		t.Fatal(err)
	}
	wantPath := "/_matrix/client/v3/rooms/%21space:example.org/state/m.space.child/%21child:example.org"
	if len(hs.stateEvents) != 1 || hs.stateEvents[0] != wantPath || string(hs.stateBodies[0]["via"]) != `["example.org"]` {
		t.Fatalf("state events = %v %v", hs.stateEvents, hs.stateBodies)
	}
	for _, test := range []struct {
		name         string
		space, child id.RoomID
		want         error
	}{
		{"itself", testSpace, testSpace, ErrInvalidSpaceChild},
		{"unjoined child", testSpace, "!other:example.org", ErrInvalidSpaceChild},
		{"not a space", testChild, testSpace, ErrSpaceChildForbidden},
	} {
		if err := svc.AddSpaceChild(context.Background(), test.space, test.child, false); !errors.Is(err, test.want) {
			t.Errorf("%s: error = %v, want %v", test.name, err, test.want)
		}
	}
	low := newSpaceTestService(t, &spaceTestServer{}, 49)
	if low.CanEditSpaceChildren(context.Background(), testSpace) {
		t.Fatal("CanEditSpaceChildren below the required level")
	}
	if err := low.AddSpaceChild(context.Background(), testSpace, testChild, false); !errors.Is(err, ErrSpaceChildForbidden) {
		t.Fatalf("error = %v", err)
	}
	if len(hs.stateEvents) != 1 {
		t.Fatalf("refused adds sent events: %v", hs.stateEvents)
	}
}

// setRoomState records a state event in roomID's current state.
func setRoomState(t *testing.T, svc *Service, roomID id.RoomID, typ event.Type, key, content string) {
	t.Helper()
	ctx := context.Background()
	_ = svc.client.DB.Room.Exec(ctx, "INSERT OR IGNORE INTO room (room_id) VALUES ($1)", roomID)
	row, err := svc.client.DB.Event.Upsert(ctx, &database.Event{RoomID: roomID, ID: id.EventID("$" + string(roomID) + typ.Type + key), Sender: inviteSelf, Type: typ.Type, StateKey: &key, Timestamp: jsontime.UnixMilliNow(), Content: jsontext.Value(content), Unsigned: jsontext.Value("{}")})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.client.DB.CurrentState.Set(ctx, roomID, typ, key, row, ""); err != nil {
		t.Fatal(err)
	}
}

// setChildParent records in testChild's state that it names space as a parent.
func setChildParent(t *testing.T, svc *Service, space id.RoomID) {
	t.Helper()
	setRoomState(t, svc, testChild, event.StateSpaceParent, string(space), `{"via":["example.org"]}`)
}

func TestAddSpaceChildAdmitsMembers(t *testing.T) {
	t.Parallel()
	const otherAllow = `{"room_id":"!other:example.org","type":"m.room_membership"}`
	const spaceAllow = `{"room_id":"!space:example.org","type":"m.room_membership"}`
	for _, test := range []struct {
		name, version, joinRules string
		level                    int
		want                     string
		err                      bool
	}{
		{name: "invite", version: "10", joinRules: `{"join_rule":"invite"}`, level: 100, want: `{"allow":[` + spaceAllow + `],"join_rule":"restricted"}`},
		{name: "no join rules", version: "10", level: 100, want: `{"allow":[` + spaceAllow + `],"join_rule":"restricted"}`},
		{name: "knock", version: "10", joinRules: `{"join_rule":"knock"}`, level: 100, want: `{"allow":[` + spaceAllow + `],"join_rule":"knock_restricted"}`},
		{name: "restricted elsewhere", version: "10", joinRules: `{"join_rule":"restricted","allow":[` + otherAllow + `]}`, level: 100, want: `{"allow":[` + otherAllow + "," + spaceAllow + `],"join_rule":"restricted"}`},
		{name: "already admitted", version: "10", joinRules: `{"join_rule":"restricted","allow":[` + spaceAllow + `]}`, level: 100},
		{name: "public", version: "10", joinRules: `{"join_rule":"public"}`, level: 100},
		{name: "old version", version: "7", joinRules: `{"join_rule":"invite"}`, level: 100, err: true},
		{name: "knock before knock_restricted", version: "8", joinRules: `{"join_rule":"knock"}`, level: 100, err: true},
		{name: "no power", version: "10", joinRules: `{"join_rule":"invite"}`, level: 0, err: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			hs := &spaceTestServer{}
			svc := newSpaceTestService(t, hs, 50)
			setRoomState(t, svc, testChild, event.StateCreate, "", `{"room_version":"`+test.version+`"}`)
			if test.joinRules != "" {
				setRoomState(t, svc, testChild, event.StateJoinRules, "", test.joinRules)
			}
			svc.mu.Lock()
			svc.roomState.SetPowerLevels(testChild, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: test.level}}, false)
			svc.mu.Unlock()

			err := svc.AddSpaceChild(context.Background(), testSpace, testChild, true)
			if test.err != errors.Is(err, ErrSpaceMembersNotAdmitted) || (!test.err && err != nil) {
				t.Fatalf("error = %v", err)
			}
			// The recorded body is a map, so its keys come out sorted.
			var got string
			for i, path := range hs.stateEvents {
				if strings.Contains(path, "/state/m.room.join_rules/") {
					raw, _ := json.Marshal(hs.stateBodies[i], json.Deterministic(true))
					got = string(raw)
				}
			}
			if got != test.want {
				t.Fatalf("join rules = %s, want %s", got, test.want)
			}
		})
	}
}

func TestAddSpaceChildSetsParent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hs := &spaceTestServer{}
	svc := newSpaceTestService(t, hs, 50)
	svc.mu.Lock()
	svc.roomState.SetPowerLevels(testChild, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: 100}}, false)
	svc.mu.Unlock()
	if err := svc.AddSpaceChild(ctx, testSpace, testChild, false); err != nil {
		t.Fatal(err)
	}
	wantParent := "/_matrix/client/v3/rooms/%21child:example.org/state/m.space.parent/%21space:example.org"
	if len(hs.stateEvents) != 2 || hs.stateEvents[1] != wantParent || string(hs.stateBodies[1]["canonical"]) != "true" || string(hs.stateBodies[1]["via"]) != `["example.org"]` {
		t.Fatalf("state events = %v %v", hs.stateEvents, hs.stateBodies)
	}

	// A room that names another parent keeps that one canonical.
	setChildParent(t, svc, "!other:example.org")
	hs.stateEvents, hs.stateBodies = nil, nil
	if err := svc.AddSpaceChild(ctx, testSpace, testChild, false); err != nil {
		t.Fatal(err)
	}
	if len(hs.stateEvents) != 2 || hs.stateBodies[1]["canonical"] != nil {
		t.Fatalf("state events = %v %v", hs.stateEvents, hs.stateBodies)
	}

	// A room that already names the space is left alone.
	setChildParent(t, svc, testSpace)
	hs.stateEvents, hs.stateBodies = nil, nil
	if err := svc.AddSpaceChild(ctx, testSpace, testChild, false); err != nil || len(hs.stateEvents) != 1 {
		t.Fatalf("error = %v, state events = %v", err, hs.stateEvents)
	}
}

func TestRemoveSpaceChild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hs := &spaceTestServer{}
	svc := newSpaceTestService(t, hs, 50)
	setChildParent(t, svc, testSpace)
	svc.mu.Lock()
	svc.roomState.SetPowerLevels(testChild, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: 100}}, false)
	svc.mu.Unlock()

	if err := svc.RemoveSpaceChild(ctx, testSpace, testChild, false); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/_matrix/client/v3/rooms/%21space:example.org/state/m.space.child/%21child:example.org",
		"/_matrix/client/v3/rooms/%21child:example.org/state/m.space.parent/%21space:example.org",
	}
	if !slices.Equal(hs.stateEvents, want) || len(hs.stateBodies[0]) != 0 || len(hs.stateBodies[1]) != 0 {
		t.Fatalf("state events = %v %v, want empty contents at %v", hs.stateEvents, hs.stateBodies, want)
	}

	// Without the power level in the room, only the space's listing goes.
	svc.mu.Lock()
	svc.roomState.SetPowerLevels(testChild, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: 0}}, false)
	svc.mu.Unlock()
	hs.stateEvents, hs.stateBodies = nil, nil
	if err := svc.RemoveSpaceChild(ctx, testSpace, testChild, false); err != nil || len(hs.stateEvents) != 1 {
		t.Fatalf("error = %v, state events = %v", err, hs.stateEvents)
	}

	low := newSpaceTestService(t, &spaceTestServer{}, 49)
	if err := low.RemoveSpaceChild(ctx, testSpace, testChild, false); !errors.Is(err, ErrSpaceChildForbidden) {
		t.Fatalf("error = %v", err)
	}
}

func TestMoveSpaceChild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hs := &spaceTestServer{}
	svc := newSpaceTestService(t, hs, 50)
	a, b, c := id.RoomID("!a:example.org"), id.RoomID("!b:example.org"), id.RoomID("!c:example.org")
	svc.store.WithLock(func(st *state.Store) {
		for _, rid := range []id.RoomID{a, b, c} {
			st.Rooms[rid] = &state.Room{ID: rid}
		}
		st.SpaceEdges[testSpace] = []id.RoomID{a, b, c}
	})
	for _, rid := range []id.RoomID{a, b, c} {
		setRoomState(t, svc, testSpace, event.StateSpaceChild, string(rid), `{"via":["example.org"],"suggested":true}`)
	}
	siblings := func() []id.RoomID {
		items, _ := svc.store.SpaceChildSiblings(testSpace, a)
		var out []id.RoomID
		for _, it := range items {
			out = append(out, it.RoomID)
		}
		return out
	}

	if err := svc.MoveSpaceChild(ctx, testSpace, c, -1); err != nil {
		t.Fatal(err)
	}
	if got := siblings(); !slices.Equal(got, []id.RoomID{a, c, b}) {
		t.Fatalf("order = %v, want a c b", got)
	}
	if len(hs.stateEvents) == 0 {
		t.Fatal("no child events written")
	}
	for i, body := range hs.stateBodies {
		if string(body["via"]) != `["example.org"]` || string(body["suggested"]) != "true" || body["order"] == nil {
			t.Fatalf("event %s = %v, want via and suggested kept with an order", hs.stateEvents[i], body)
		}
	}

	hs.failState = true
	if err := svc.MoveSpaceChild(ctx, testSpace, b, -2); err == nil {
		t.Fatal("expected the refused write to fail")
	}
	if got := siblings(); !slices.Equal(got, []id.RoomID{a, c, b}) {
		t.Fatalf("order after a refused move = %v, want a c b", got)
	}
	if err := svc.MoveSpaceChild(ctx, testSpace, a, -1); !errors.Is(err, ErrInvalidSpaceChild) {
		t.Fatalf("moving the first room up: error = %v", err)
	}
}

func TestRemoveSpaceChildRevokesMembers(t *testing.T) {
	t.Parallel()
	const otherAllow = `{"room_id":"!other:example.org","type":"m.room_membership"}`
	const spaceAllow = `{"room_id":"!space:example.org","type":"m.room_membership"}`
	for _, test := range []struct {
		name, joinRules string
		level           int
		canRevoke       bool
		want            string
		err             bool
	}{
		{name: "restricted", joinRules: `{"join_rule":"restricted","allow":[` + spaceAllow + `]}`, level: 100, canRevoke: true, want: `{"join_rule":"invite"}`},
		{name: "knock_restricted", joinRules: `{"join_rule":"knock_restricted","allow":[` + spaceAllow + `]}`, level: 100, canRevoke: true, want: `{"join_rule":"knock"}`},
		{name: "other rooms admitted", joinRules: `{"join_rule":"restricted","allow":[` + otherAllow + "," + spaceAllow + `]}`, level: 100, canRevoke: true, want: `{"allow":[` + otherAllow + `],"join_rule":"restricted"}`},
		{name: "space not admitted", joinRules: `{"join_rule":"restricted","allow":[` + otherAllow + `]}`, level: 100},
		{name: "invite", joinRules: `{"join_rule":"invite"}`, level: 100},
		{name: "no power", joinRules: `{"join_rule":"restricted","allow":[` + spaceAllow + `]}`, level: 0, err: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			hs := &spaceTestServer{}
			svc := newSpaceTestService(t, hs, 50)
			setRoomState(t, svc, testChild, event.StateJoinRules, "", test.joinRules)
			svc.mu.Lock()
			svc.roomState.SetPowerLevels(testChild, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: test.level}}, false)
			svc.mu.Unlock()
			if got := svc.CanRevokeSpaceMembers(ctx, testChild, testSpace); got != test.canRevoke {
				t.Fatalf("CanRevokeSpaceMembers = %v", got)
			}

			err := svc.RemoveSpaceChild(ctx, testSpace, testChild, true)
			if test.err != errors.Is(err, ErrSpaceMembersStillAdmitted) || (!test.err && err != nil) {
				t.Fatalf("error = %v", err)
			}
			// The recorded body is a map, so its keys come out sorted.
			var got string
			for i, path := range hs.stateEvents {
				if strings.Contains(path, "/state/m.room.join_rules/") {
					raw, _ := json.Marshal(hs.stateBodies[i], json.Deterministic(true))
					got = string(raw)
				}
			}
			if got != test.want {
				t.Fatalf("join rules = %s, want %s", got, test.want)
			}
		})
	}
}
