// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"slices"
	"testing"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

func TestUpgradeVia(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		sender id.UserID
		want   []string
	}{
		{"@mod:upgrader.example", []string{"upgrader.example"}},
		{"@mod:upgrader.example:8448", []string{"upgrader.example:8448"}},
		{"", nil},
		{"not-a-user", nil},
	} {
		if got := upgradeVia(test.sender); !slices.Equal(got, test.want) {
			t.Errorf("upgradeVia(%q) = %v, want %v", test.sender, got, test.want)
		}
	}
}

func TestGetRoomDetailsTombstoneVia(t *testing.T) {
	t.Parallel()
	const (
		oldRoom = id.RoomID("!old:example.org")
		newRoom = id.RoomID("!AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg")
	)
	svc := newHicliTestService(t, http.NotFoundHandler())
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[oldRoom] = &state.Room{ID: oldRoom, Name: "Old"}
	})
	ctx := context.Background()
	key := ""
	_ = svc.client.DB.Room.Exec(ctx, "INSERT OR IGNORE INTO room (room_id) VALUES ($1)", oldRoom)
	row, err := svc.client.DB.Event.Upsert(ctx, &database.Event{
		RoomID: oldRoom, ID: "$tombstone", Sender: "@mod:upgrader.example",
		Type: event.StateTombstone.Type, StateKey: &key, Timestamp: jsontime.UnixMilliNow(),
		Content:  jsontext.Value(`{"body":"moved","replacement_room":"` + string(newRoom) + `"}`),
		Unsigned: jsontext.Value("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.client.DB.CurrentState.Set(ctx, oldRoom, event.StateTombstone, key, row, ""); err != nil {
		t.Fatal(err)
	}

	d := svc.GetRoomDetails(ctx, oldRoom)
	if d.TombstoneReplacement != newRoom {
		t.Fatalf("TombstoneReplacement = %q, want %q", d.TombstoneReplacement, newRoom)
	}
	if want := []string{"upgrader.example"}; !slices.Equal(d.TombstoneVia, want) {
		t.Fatalf("TombstoneVia = %v, want %v", d.TombstoneVia, want)
	}
}

func TestGetRoomDetailsPredecessorVia(t *testing.T) {
	t.Parallel()
	const (
		oldRoom = id.RoomID("!old:example.org")
		newRoom = id.RoomID("!AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg")
	)
	svc := newHicliTestService(t, http.NotFoundHandler())
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[newRoom] = &state.Room{ID: newRoom, Name: "New"}
	})
	ctx := context.Background()
	key := ""
	_ = svc.client.DB.Room.Exec(ctx, "INSERT OR IGNORE INTO room (room_id) VALUES ($1)", newRoom)
	row, err := svc.client.DB.Event.Upsert(ctx, &database.Event{
		RoomID: newRoom, ID: "$create", Sender: "@mod:upgrader.example",
		Type: event.StateCreate.Type, StateKey: &key, Timestamp: jsontime.UnixMilliNow(),
		Content:  jsontext.Value(`{"room_version":"12","predecessor":{"room_id":"` + string(oldRoom) + `"}}`),
		Unsigned: jsontext.Value("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.client.DB.CurrentState.Set(ctx, newRoom, event.StateCreate, key, row, ""); err != nil {
		t.Fatal(err)
	}

	d := svc.GetRoomDetails(ctx, newRoom)
	if d.Predecessor != oldRoom {
		t.Fatalf("Predecessor = %q, want %q", d.Predecessor, oldRoom)
	}
	if want := []string{"upgrader.example"}; !slices.Equal(d.PredecessorVia, want) {
		t.Fatalf("PredecessorVia = %v, want %v", d.PredecessorVia, want)
	}
}
