package hicli

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/slidingsync"
)

// MSC4311: the stripped m.room.create event of a sliding sync invite reaches
// the stored invite, and a later update of the same invite without stripped
// state keeps it.
func TestSlidingInviteStoresCreateEvent(t *testing.T) {
	h, ctx, sc := leftClient(t)
	const roomID = id.RoomID("!s5bSnmYcB7fAj0cKcKWqcGhNXMw8wpvA1UAH8C8qvXY")
	process := func(body string) {
		t.Helper()
		var resp slidingsync.Response
		if err := json.Unmarshal([]byte(body), &resp); err != nil {
			t.Fatal(err)
		}
		out, _ := slidingsync.ToRespSync(&resp, "")
		for rid, room := range out.Rooms.Invite {
			if err := h.processSyncInvitedRoom(ctx, rid, room); err != nil {
				t.Fatal(err)
			}
		}
	}
	process(`{"pos": "1", "rooms": {"!s5bSnmYcB7fAj0cKcKWqcGhNXMw8wpvA1UAH8C8qvXY": {"membership": "invite", "initial": true, "stripped_state": [
		{"type": "m.room.create", "state_key": "", "sender": "@a:x", "content": {"room_version": "12", "type": "m.space"}},
		{"type": "m.room.name", "state_key": "", "sender": "@a:x", "content": {"name": "Club"}},
		{"type": "m.room.member", "state_key": "@test:example.org", "sender": "@a:x", "content": {"membership": "invite"}}
	]}}}`)
	if len(sc.InvitedRooms) != 1 {
		t.Fatalf("invites announced = %d, want 1", len(sc.InvitedRooms))
	}
	process(`{"pos": "2", "rooms": {"!s5bSnmYcB7fAj0cKcKWqcGhNXMw8wpvA1UAH8C8qvXY": {"membership": "invite", "bump_stamp": 5}}}`)

	stored, err := h.DB.InvitedRoom.Get(ctx, roomID)
	if err != nil || stored == nil {
		t.Fatalf("stored invite = %v, %v", stored, err)
	}
	var create *event.Event
	for _, evt := range stored.InviteState {
		if evt.Type == event.StateCreate && evt.GetStateKey() == "" {
			create = evt
		}
	}
	if create == nil {
		t.Fatalf("m.room.create missing from stored invite state: %d events", len(stored.InviteState))
	}
	raw := create.Content.VeryRaw
	if gjson.GetBytes(raw, "type").Str != string(event.RoomTypeSpace) || gjson.GetBytes(raw, "room_version").Str != "12" || create.Sender != "@a:x" {
		t.Errorf("stored create event = %s from %s", raw, create.Sender)
	}
}
