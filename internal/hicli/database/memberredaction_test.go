// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"database/sql"
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestUpgradeMarksMemberRedactions(t *testing.T) {
	raw, db := openTestDB(t)
	ctx := t.Context()
	const room id.RoomID = "!room:example.org"
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	for evtID, unsigned := range map[string]string{
		"$banned": `{"redacted_because":{"type":"m.room.member","event_id":"$ban"}}`,
		"$plain":  `{}`,
		"$null":   `null`,
	} {
		if _, err := raw.Exec("INSERT INTO event (room_id, event_id, sender, type, timestamp, content, unsigned) VALUES (?, ?, '@bob:example.org', 'm.room.message', 1, '{}', ?)", room, evtID, unsigned); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("UPDATE version SET version = 43, compat = 43"); err != nil {
		t.Fatal(err)
	}
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	for evtID, want := range map[string]string{"$banned": "$ban", "$plain": "", "$null": ""} {
		var got sql.NullString
		if err := raw.QueryRow("SELECT redacted_by FROM event WHERE event_id = ?", evtID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got.String != want {
			t.Errorf("%s redacted by %q, want %q", evtID, got.String, want)
		}
	}
}
