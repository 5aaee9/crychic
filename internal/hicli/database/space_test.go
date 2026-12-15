// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestGetTopLevelIDsFollowsSpaceOrder(t *testing.T) {
	raw, err := sqlite.Open("file:"+t.TempDir()+"/matrix.db", SearchTextFunction())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	ctx := t.Context()
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	const user id.UserID = "@alice:example.org"
	for _, room := range []id.RoomID{"!a:example.org", "!b:example.org", "!c:example.org"} {
		if err := db.Room.CreateRow(ctx, room); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec("UPDATE room SET room_type = 'm.space' WHERE room_id = ?", room); err != nil {
			t.Fatal(err)
		}
	}
	order := json.RawMessage(`{"order":"a"}`)
	unstable := event.Type{Type: "org.matrix.msc3230.space_order", Class: event.AccountDataEventType}
	if _, err := db.AccountData.PutRoom(ctx, user, "!c:example.org", unstable, order); err != nil {
		t.Fatal(err)
	}
	other := event.Type{Type: "m.space_order", Class: event.AccountDataEventType}
	if _, err := db.AccountData.PutRoom(ctx, user, "!b:example.org", other, order); err != nil {
		t.Fatal(err)
	}
	got, err := db.SpaceEdge.GetTopLevelIDs(ctx, user)
	if want := []id.RoomID{"!c:example.org", "!a:example.org", "!b:example.org"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("GetTopLevelIDs = %v, %v; want %v", got, err, want)
	}
}
