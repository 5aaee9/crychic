// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"encoding/json/jsontext"
	"testing"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const unsentRoom id.RoomID = "!unsent:example.org"

func insertUnsentTestEvent(t *testing.T, db *Database, evt *Event) EventRowID {
	t.Helper()
	evt.RoomID, evt.Sender, evt.Unsigned = unsentRoom, "@alice:example.org", jsontext.Value(`{}`)
	rowID, err := db.Event.Insert(t.Context(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestUpdateIDReplacesEchoOfEdit(t *testing.T) {
	db := newTestDatabase(t)
	ctx := t.Context()
	if err := db.Room.CreateRow(ctx, unsentRoom); err != nil {
		t.Fatal(err)
	}
	content := jsontext.Value(`{"msgtype":"m.text","body":"x"}`)
	target := insertUnsentTestEvent(t, db, &Event{ID: "$target", Type: event.EventMessage.Type, Timestamp: jsontime.UMInt(1000), Content: content})
	edit := func(evtID id.EventID, ts int64) *Event {
		return &Event{ID: evtID, Type: event.EventMessage.Type, Timestamp: jsontime.UMInt(ts), Content: content, RelatesTo: "$target", RelationType: event.RelReplace}
	}
	// The local clock is ahead, so the target points at the echo.
	echo := edit("~txn", 3000)
	echo.TransactionID = "txn"
	echoRow := insertUnsentTestEvent(t, db, echo)
	sentRow := insertUnsentTestEvent(t, db, edit("$edit", 2000))

	got, err := db.Event.UpdateID(ctx, echoRow, "$edit")
	if err != nil || got != sentRow {
		t.Fatalf("UpdateID = %d, %v, want %d", got, err, sentRow)
	}
	if evt, err := db.Event.GetByRowID(ctx, echoRow); err != nil || evt != nil {
		t.Fatalf("echo = %v, %v, want none", evt, err)
	}
	if evt, err := db.Event.GetByRowID(ctx, target); err != nil || evt.LastEditRowID != sentRow {
		t.Fatalf("target = %+v, %v, want last edit %d", evt, err, sentRow)
	}
}
