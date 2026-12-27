// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"database/sql"
	"encoding/json/jsontext"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func openReceiptTestDB(t *testing.T) (*Database, *sql.DB) {
	t.Helper()
	raw, err := sqlite.Open("file:" + t.TempDir() + "/matrix.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	if err := db.Upgrade(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, raw
}

func TestUpgradeV46ToV47NormalizesThreadReceipts(t *testing.T) {
	db, raw := openReceiptTestDB(t)
	ctx := t.Context()

	// Reset to v46 with the legacy index to exercise upgradeV47 end-to-end.
	for _, stmt := range []string{
		"DROP INDEX IF EXISTS receipt_event_idx",
		"CREATE INDEX receipt_event_idx ON receipt (room_id, event_id)",
		"UPDATE version SET version = 46, compat = 46",
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	rid := id.RoomID("!room:example.org")
	if err := db.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Event.Upsert(ctx, &Event{
		RoomID:    rid,
		ID:        "$root",
		Sender:    "@alice:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(1000)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"root"}`),
		Unsigned:  jsontext.Value("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Event.Upsert(ctx, &Event{
		RoomID:       rid,
		ID:           "$reply1",
		Sender:       "@bob:example.org",
		Type:         "m.room.message",
		Timestamp:    jsontime.UM(time.UnixMilli(2000)),
		RelationType: event.RelThread,
		RelatesTo:    "$root",
		Content:      jsontext.Value(`{"msgtype":"m.text","body":"r1"}`),
		Unsigned:     jsontext.Value("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Event.Upsert(ctx, &Event{
		RoomID:       rid,
		ID:           "$reply2",
		Sender:       "@carol:example.org",
		Type:         "m.room.message",
		Timestamp:    jsontime.UM(time.UnixMilli(3000)),
		RelationType: event.RelThread,
		RelatesTo:    "$root",
		Content:      jsontext.Value(`{"msgtype":"m.text","body":"r2"}`),
		Unsigned:     jsontext.Value("{}"),
	}); err != nil {
		t.Fatal(err)
	}

	// Seed:
	// - bob has an unthreaded receipt pointing at thread reply $reply1 (must move to thread $root)
	// - carol has an unthreaded receipt pointing at $reply1 (ts 2000) AND an existing newer thread receipt at $reply2 (ts 3000) -> keep $reply2, delete empty thread row
	// - dave has a normal main-timeline unthreaded receipt at $root -> must stay intact
	if err := db.Receipt.PutMany(ctx, rid,
		&Receipt{UserID: "@bob:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "", EventID: "$reply1", Timestamp: jsontime.UM(time.UnixMilli(2000))},
		&Receipt{UserID: "@carol:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "", EventID: "$reply1", Timestamp: jsontime.UM(time.UnixMilli(2000))},
		&Receipt{UserID: "@carol:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "$root", EventID: "$reply2", Timestamp: jsontime.UM(time.UnixMilli(3000))},
		&Receipt{UserID: "@dave:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "", EventID: "$root", Timestamp: jsontime.UM(time.UnixMilli(1500))},
	); err != nil {
		t.Fatal(err)
	}

	if err := db.Upgrade(ctx); err != nil {
		t.Fatalf("upgrade v46->v47: %v", err)
	}

	rows, err := raw.Query("SELECT user_id, thread_id, event_id, timestamp FROM receipt WHERE room_id = ? ORDER BY user_id, thread_id", rid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	type row struct {
		user   string
		thread string
		evt    string
		ts     int64
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.user, &r.thread, &r.evt, &r.ts); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	want := []row{
		{"@bob:example.org", "$root", "$reply1", 2000},
		{"@carol:example.org", "$root", "$reply2", 3000},
		{"@dave:example.org", "", "$root", 1500},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestGetMainReadInRangeIncludesHiddenAndExcludesThreads(t *testing.T) {
	db, _ := openReceiptTestDB(t)
	ctx := t.Context()
	rid := id.RoomID("!room:example.org")
	if err := db.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}

	r1 := insertTimelineTestEvent(t, db, rid, "$m1", 1000)
	r2 := insertTimelineTestEvent(t, db, rid, "$m2", 2000)
	rReact, err := db.Event.Upsert(ctx, &Event{
		RoomID:       rid,
		ID:           "$react",
		Sender:       "@bob:example.org",
		Type:         "m.reaction",
		Timestamp:    jsontime.UM(time.UnixMilli(3000)),
		RelationType: event.RelAnnotation,
		RelatesTo:    "$m1",
		Content:      jsontext.Value(`{"m.relates_to":{"rel_type":"m.annotation","event_id":"$m1","key":"👍"}}`),
		Unsigned:     jsontext.Value("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	rThread, err := db.Event.Upsert(ctx, &Event{
		RoomID:       rid,
		ID:           "$t1",
		Sender:       "@carol:example.org",
		Type:         "m.room.message",
		Timestamp:    jsontime.UM(time.UnixMilli(4000)),
		RelationType: event.RelThread,
		RelatesTo:    "$m1",
		Content:      jsontext.Value(`{"msgtype":"m.text","body":"thread"}`),
		Unsigned:     jsontext.Value("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}

	tuples, err := db.Timeline.Append(ctx, rid, []EventRowID{r1, r2, rReact, rThread})
	if err != nil {
		t.Fatal(err)
	}
	posByRow := make(map[EventRowID]TimelinePos, len(tuples))
	for _, tup := range tuples {
		posByRow[tup.Event] = tup.Timeline
	}

	if err := db.Receipt.PutMany(ctx, rid,
		&Receipt{UserID: "@bob:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "", EventID: "$react", Timestamp: jsontime.UM(time.UnixMilli(3000))},
		&Receipt{UserID: "@carol:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "", EventID: "$m2", Timestamp: jsontime.UM(time.UnixMilli(2500))},
		&Receipt{UserID: "@carol:example.org", ReceiptType: event.ReceiptTypeRead, ThreadID: "$m1", EventID: "$t1", Timestamp: jsontime.UM(time.UnixMilli(4000))},
	); err != nil {
		t.Fatal(err)
	}

	got, err := db.Receipt.GetMainReadInRange(ctx, rid, posByRow[r1], posByRow[r2], true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d receipts (%+v), want 2", len(got), got)
	}
	if got[0].UserID != "@bob:example.org" || got[0].EventID != "$react" || got[0].TimelinePos != posByRow[rReact] {
		t.Fatalf("got[0] = %+v, want bob@$react pos=%+v", got[0], posByRow[rReact])
	}
	if got[1].UserID != "@carol:example.org" || got[1].EventID != "$m2" || got[1].TimelinePos != posByRow[r2] {
		t.Fatalf("got[1] = %+v, want carol@$m2 pos=%+v", got[1], posByRow[r2])
	}
}
