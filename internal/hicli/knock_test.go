package hicli

import (
	"encoding/json"
	"testing"

	"go.mau.fi/util/jsontime"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/slidingsync"
)

const knockTestRoom = id.RoomID("!knock:example.org")

func knockSyncResponse(t *testing.T) *mautrix.RespSync {
	t.Helper()
	var resp slidingsync.Response
	if err := json.Unmarshal([]byte(`{"pos": "2", "rooms": {"!knock:example.org": {"membership": "knock", "stripped_state": [
		{"type": "m.room.name", "state_key": "", "sender": "@a:x", "content": {"name": "Club"}},
		{"type": "m.room.member", "state_key": "@test:example.org", "sender": "@test:example.org", "content": {"membership": "knock"}}
	]}}}`), &resp); err != nil {
		t.Fatal(err)
	}
	out, _ := slidingsync.ToRespSync(&resp, "")
	return out
}

func storeKnockAsInvite(t *testing.T, h *HiClient) {
	t.Helper()
	member := &event.Event{
		Type:     event.StateMember,
		StateKey: ptr.Ptr("@test:example.org"),
		Sender:   "@test:example.org",
		Content:  event.Content{VeryRaw: json.RawMessage(`{"membership":"knock"}`)},
	}
	if err := h.DB.InvitedRoom.Upsert(t.Context(), &database.InvitedRoom{ID: knockTestRoom, CreatedAt: jsontime.UnixMilliNow(), InviteState: []*event.Event{member}}); err != nil {
		t.Fatal(err)
	}
}

// A room the user knocked on is not an invite: sync stores nothing for it.
func TestSlidingKnockIsNotStoredAsInvite(t *testing.T) {
	h, ctx, sc := leftClient(t)
	if err := h.processSyncResponse(ctx, knockSyncResponse(t), "1", nil); err != nil {
		t.Fatal(err)
	}
	if len(sc.InvitedRooms) != 0 || len(sc.LeftRooms) != 0 || len(sc.Rooms) != 0 {
		t.Fatalf("knock announced: invites %d, left %v, rooms %d", len(sc.InvitedRooms), sc.LeftRooms, len(sc.Rooms))
	}
	if stored, err := h.DB.InvitedRoom.Get(ctx, knockTestRoom); err != nil || stored != nil {
		t.Fatalf("stored invite = %v, %v", stored, err)
	}
}

// An invite saved from a knock before knocks were told apart leaves the
// invite list on the next knock update.
func TestSlidingKnockDropsStaleInvite(t *testing.T) {
	h, ctx, sc := leftClient(t)
	storeKnockAsInvite(t, h)
	if err := h.processSyncResponse(ctx, knockSyncResponse(t), "1", nil); err != nil {
		t.Fatal(err)
	}
	if stored, err := h.DB.InvitedRoom.Get(ctx, knockTestRoom); err != nil || stored != nil {
		t.Fatalf("stale invite kept: %v, %v", stored, err)
	}
	if len(sc.LeftRooms) != 1 || sc.LeftRooms[0] != knockTestRoom || len(sc.ArchivedRooms) != 0 || len(sc.InvitedRooms) != 0 {
		t.Fatalf("payload = left %v, archived %d, invites %d", sc.LeftRooms, len(sc.ArchivedRooms), len(sc.InvitedRooms))
	}
}

// A room the user left and then knocked on again stays in the archive when its
// stale invite goes.
func TestSlidingKnockKeepsArchivedRoom(t *testing.T) {
	h, ctx, sc := leftClient(t)
	var left mautrix.SyncLeftRoom
	if err := json.Unmarshal([]byte(`{"timeline":{"events":[{"type":"m.room.member","state_key":"@test:example.org","event_id":"$l","origin_server_ts":123,"sender":"@test:example.org","content":{"membership":"leave"},"unsigned":{"prev_content":{"membership":"join"}}}]}}`), &left); err != nil {
		t.Fatal(err)
	}
	if err := h.processSyncLeftRoom(ctx, knockTestRoom, &left, nil); err != nil {
		t.Fatal(err)
	}
	storeKnockAsInvite(t, h)
	sc.LeftRooms, sc.ArchivedRooms = nil, nil
	if err := h.processSyncResponse(ctx, knockSyncResponse(t), "1", nil); err != nil {
		t.Fatal(err)
	}
	if len(sc.LeftRooms) != 1 || len(sc.ArchivedRooms) != 1 || sc.ArchivedRooms[0].ID != knockTestRoom {
		t.Fatalf("payload = left %v, archived %+v", sc.LeftRooms, sc.ArchivedRooms)
	}
	if archived, err := h.DB.Room.IsArchived(ctx, knockTestRoom); err != nil || !archived {
		t.Fatalf("archived = %v, %v", archived, err)
	}
}
