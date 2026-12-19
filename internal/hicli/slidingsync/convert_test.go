package slidingsync

import (
	"encoding/json/v2"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestToRespSync(t *testing.T) {
	var resp Response
	err := json.Unmarshal([]byte(`{
		"pos": "p1",
		"rooms": {
			"!j:x": {
				"membership": "join",
				"heroes": [{"user_id": "@b:x"}],
				"joined_count": 2,
				"required_state": [
					{"type": "m.room.create", "state_key": "", "sender": "@a:x", "content": {}},
					{"type": "m.room.topic", "state_key": ""}
				],
				"timeline": [{"type": "m.room.message", "sender": "@a:x", "event_id": "$1", "content": {"body": "hi"}}],
				"limited": true,
				"prev_batch": "pb"
			},
			"!i:x": {"membership": "invite", "stripped_state": [{"type": "m.room.name", "state_key": "", "sender": "@a:x", "content": {"name": "n"}}]},
			"!l:x": {"membership": "ban"}
		},
		"extensions": {
			"to_device": {"next_batch": "td2", "events": [{"type": "m.room_key", "sender": "@a:x", "content": {}}]},
			"e2ee": {"device_lists": {"changed": ["@b:x"]}, "device_one_time_keys_count": {"signed_curve25519": 5}},
			"account_data": {"global": [{"type": "m.direct", "content": {}}], "rooms": {"!i:x": [{"type": "m.tag", "content": {}}]}},
			"typing": {"rooms": {"!e:x": {"content": {"user_ids": ["@b:x"]}}}}
		}
	}`), &resp)
	if err != nil {
		t.Fatal(err)
	}
	out, stubs := ToRespSync(&resp, "v3token")
	if out.NextBatch != "v3token" {
		t.Errorf("next_batch = %q", out.NextBatch)
	}
	j := out.Rooms.Join["!j:x"]
	if j == nil || len(j.State.Events) != 0 || j.StateAfter == nil || len(j.StateAfter.Events) != 1 || !j.Timeline.Limited || j.Timeline.PrevBatch != "pb" || len(j.Timeline.Events) != 1 {
		t.Fatalf("joined room = %+v", j)
	}
	if len(j.Summary.Heroes) != 1 || *j.Summary.JoinedMemberCount != 2 {
		t.Errorf("summary = %+v", j.Summary)
	}
	if len(stubs[id.RoomID("!j:x")]) != 1 {
		t.Errorf("stubs = %v", stubs)
	}
	expanded, _ := ToRespSync(&Response{Rooms: map[id.RoomID]*RoomResult{"!x:x": {ExpandedTimeline: true}}}, "")
	if !expanded.Rooms.Join["!x:x"].Timeline.Limited {
		t.Error("expanded timeline not treated as limited")
	}
	if len(out.Rooms.Invite["!i:x"].State.Events) != 1 || out.Rooms.Leave["!l:x"] == nil {
		t.Error("invite or ban not mapped")
	}
	if _, ok := out.Rooms.Join["!i:x"]; ok {
		t.Error("account data created joined entry for invited room")
	}
	e := out.Rooms.Join["!e:x"]
	if e == nil || len(e.Ephemeral.Events) != 1 || e.Ephemeral.Events[0].Type != event.EphemeralEventTyping {
		t.Errorf("typing-only room = %+v", e)
	}
	if len(out.ToDevice.Events) != 1 || out.DeviceOTKCount.SignedCurve25519 != 5 || len(out.DeviceLists.Changed) != 1 || len(out.AccountData.Events) != 1 {
		t.Error("extensions not mapped")
	}
}

// MSC4311 makes m.room.create a required stripped state event, because room
// IDs from MSC4291 room versions carry no server name. The invite mapping must
// carry it through unchanged in both response shapes.
func TestToRespSyncKeepsStrippedCreateEvent(t *testing.T) {
	const (
		invite = id.RoomID("!s5bSnmYcB7fAj0cKcKWqcGhNXMw8wpvA1UAH8C8qvXY")
		legacy = id.RoomID("!u:x")
	)
	stable := []byte(`{"pos": "p", "rooms": {
		"!s5bSnmYcB7fAj0cKcKWqcGhNXMw8wpvA1UAH8C8qvXY": {"membership": "invite", "stripped_state": [
			{"type": "m.room.create", "state_key": "", "sender": "@a:x", "content": {"room_version": "12", "type": "m.space"}},
			{"type": "m.room.member", "state_key": "@me:x", "sender": "@a:x", "content": {"membership": "invite"}}
		]}
	}}`)
	unstable := []byte(`{"pos": "p", "rooms": {
		"!u:x": {"invite_state": [
			{"type": "m.room.create", "state_key": "", "sender": "@a:x", "content": {"room_version": "10", "type": "m.space"}},
			{"type": "m.room.member", "state_key": "@me:x", "sender": "@a:x", "content": {"membership": "invite"}}
		]}
	}}`)
	var resp, unstableResp Response
	if err := json.Unmarshal(stable, &resp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(unstable, &unstableResp); err != nil {
		t.Fatal(err)
	}
	if err := normalizeUnstableResponse(unstable, &unstableResp, "@me:x"); err != nil {
		t.Fatal(err)
	}
	out, _ := ToRespSync(&resp, "")
	unstableOut, _ := ToRespSync(&unstableResp, "")

	tests := []struct {
		name    string
		room    *mautrix.SyncInvitedRoom
		version string
		space   bool
	}{
		{"invite", out.Rooms.Invite[invite], "12", true},
		{"unstable invite_state", unstableOut.Rooms.Invite[legacy], "10", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.room == nil {
				t.Fatal("room not mapped to an invite")
			}
			var create *event.Event
			for _, evt := range tt.room.BestState() {
				if evt.Type == event.StateCreate && evt.GetStateKey() == "" {
					create = evt
				}
			}
			if create == nil {
				t.Fatal("m.room.create missing from stripped state")
			}
			var content struct {
				RoomVersion string         `json:"room_version"`
				Type        event.RoomType `json:"type"`
			}
			if err := json.Unmarshal(create.Content.VeryRaw, &content); err != nil {
				t.Fatal(err)
			}
			if content.RoomVersion != tt.version || (content.Type == event.RoomTypeSpace) != tt.space || create.Sender != "@a:x" {
				t.Errorf("create event = %s from %s", create.Content.VeryRaw, create.Sender)
			}
		})
	}
}

// ToRespSync keeps the difference between an empty list, which asks for a
// new fallback key, and a missing field, which says nothing.
func TestToRespSyncFallbackKeyTypes(t *testing.T) {
	for _, tc := range []struct {
		extensions string
		want       []id.KeyAlgorithm
	}{
		{`{"e2ee":{"device_unused_fallback_key_types":[]}}`, []id.KeyAlgorithm{}},
		{`{"e2ee":{"device_unused_fallback_key_types":["signed_curve25519"]}}`, []id.KeyAlgorithm{id.KeyAlgorithmSignedCurve25519}},
		{`{"e2ee":{}}`, nil},
		{`{}`, nil},
	} {
		var resp Response
		if err := json.Unmarshal([]byte(`{"pos":"p","extensions":`+tc.extensions+`}`), &resp); err != nil {
			t.Fatal(err)
		}
		out, _ := ToRespSync(&resp, "")
		if (out.FallbackKeys == nil) != (tc.want == nil) || len(out.FallbackKeys) != len(tc.want) {
			t.Errorf("%s: fallback key types = %#v, want %#v", tc.extensions, out.FallbackKeys, tc.want)
			continue
		}
		for i := range tc.want {
			if out.FallbackKeys[i] != tc.want[i] {
				t.Errorf("%s: fallback key types = %v, want %v", tc.extensions, out.FallbackKeys, tc.want)
			}
		}
	}
}

// A knocked room's stripped_state is knock_state in /v3/sync. Mapping it to an
// invite shows a pending request to join as an invite with no inviter.
func TestToRespSyncKnockIsNotInvite(t *testing.T) {
	stable := []byte(`{"pos": "p", "rooms": {
		"!k:x": {"membership": "knock", "stripped_state": [
			{"type": "m.room.name", "state_key": "", "sender": "@a:x", "content": {"name": "Club"}},
			{"type": "m.room.member", "state_key": "@me:x", "sender": "@me:x", "content": {"membership": "knock"}}
		]}
	}, "extensions": {"account_data": {"rooms": {"!k:x": [{"type": "m.tag", "content": {}}]}}, "typing": {"rooms": {"!k:x": {"content": {"user_ids": []}}}}}}`)
	// Synapse's unstable endpoint sends knock state as invite_state and no
	// membership. compat(element-hq/synapse#20599)
	unstable := []byte(`{"pos": "p", "rooms": {
		"!k:x": {"invite_state": [
			{"type": "m.room.name", "state_key": "", "sender": "@a:x", "content": {"name": "Club"}},
			{"type": "m.room.member", "state_key": "@me:x", "sender": "@me:x", "content": {"membership": "knock"}}
		]}
	}}`)
	var resp, unstableResp Response
	if err := json.Unmarshal(stable, &resp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(unstable, &unstableResp); err != nil {
		t.Fatal(err)
	}
	if err := normalizeUnstableResponse(unstable, &unstableResp, "@me:x"); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]*Response{"stable": &resp, "unstable": &unstableResp} {
		t.Run(name, func(t *testing.T) {
			out, _ := ToRespSync(r, "")
			if _, ok := out.Rooms.Invite["!k:x"]; ok {
				t.Fatal("knocked room mapped to an invite")
			}
			if _, ok := out.Rooms.Join["!k:x"]; ok {
				t.Fatal("extensions created a joined entry for the knocked room")
			}
			knock := out.Rooms.Knock["!k:x"]
			if knock == nil || len(knock.BestState()) != 2 {
				t.Fatalf("knocked room = %+v", knock)
			}
		})
	}
}
