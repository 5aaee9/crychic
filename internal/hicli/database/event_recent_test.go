// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func TestGetRecentMessagesOfTypes(t *testing.T) {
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
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	const room = id.RoomID("!r:example.org")
	const member = "org.matrix.msc4143.rtc.member"
	if _, err := raw.Exec("INSERT INTO room (room_id) VALUES (?)", string(room)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	add := func(evtID id.EventID, typ, decryptedType string, sent time.Time, stateKey *string, sticky time.Duration) {
		t.Helper()
		evt := &Event{
			RoomID: room, ID: evtID, Sender: "@carol:example.org", Type: typ, DecryptedType: decryptedType, StateKey: stateKey,
			Timestamp: jsontime.UM(sent), Content: json.RawMessage(`{}`), Unsigned: json.RawMessage(`{}`), StickyDuration: jsontime.MS(sticky),
		}
		if decryptedType != "" {
			evt.Decrypted = json.RawMessage(`{}`)
		}
		if _, err := db.Event.Upsert(t.Context(), evt); err != nil {
			t.Fatal(err)
		}
	}
	add("$plain", member, "", now.Add(-time.Minute), nil, 0)
	add("$encrypted", "m.room.encrypted", member, now.Add(-time.Minute), nil, 0)
	add("$sticky", member, "", now.Add(-time.Minute), nil, time.Hour)
	add("$state", member, "", now.Add(-time.Minute), new(""), 0)
	add("$old", member, "", now.Add(-2*time.Hour), nil, 0)
	add("$message", "m.room.message", "", now.Add(-time.Minute), nil, 0)

	got, err := db.Event.GetRecentMessagesOfTypes(t.Context(), room, time.Hour, member, "m.rtc.member")
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]id.EventID, 0, len(got))
	for _, evt := range got {
		ids = append(ids, evt.ID)
	}
	slices.Sort(ids)
	if want := []id.EventID{"$encrypted", "$plain"}; !slices.Equal(ids, want) {
		t.Fatalf("events = %v, want %v", ids, want)
	}
}
