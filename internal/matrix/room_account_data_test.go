// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"path/filepath"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestGetRoomAccountDataSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, db := openMatrixTestDB(t, filepath.Join(t.TempDir(), "matrix.db"))
	const me = id.UserID("@me:example.org")
	const room = id.RoomID("!room:example.org")
	const otherRoom = id.RoomID("!other:example.org")

	for _, rid := range []id.RoomID{room, otherRoom} {
		if err := db.Room.CreateRow(ctx, rid); err != nil {
			t.Fatalf("create room row %s: %v", rid, err)
		}
	}
	put := func(rid id.RoomID, typ, content string) {
		t.Helper()
		if _, err := db.AccountData.PutRoom(ctx, me, rid, event.Type{Type: typ, Class: event.AccountDataEventType}, jsontext.Value(content)); err != nil {
			t.Fatalf("put room data %s in %s: %v", typ, rid, err)
		}
	}
	put(room, "m.fully_read", `{"event_id":"$read"}`)
	put(room, "m.tag", `{"tags":{}}`)
	put(otherRoom, "org.example.other", `{}`)
	if _, err := db.AccountData.Put(ctx, me, event.Type{Type: "m.direct", Class: event.AccountDataEventType}, jsontext.Value(`{}`)); err != nil {
		t.Fatalf("put global data: %v", err)
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.UserID = me })
	svc := &Service{store: st, client: &hicli.HiClient{DB: db}}
	src, err := svc.GetRoomAccountDataSource(ctx, room)
	if err != nil {
		t.Fatalf("GetRoomAccountDataSource: %v", err)
	}
	if len(src.Entries) != 2 {
		t.Fatalf("entries = %+v, want only the two events for %s", src.Entries, room)
	}
	if src.Entries[0].Type != "m.fully_read" || src.Entries[1].Type != "m.tag" {
		t.Fatalf("types = %q, %q, want sorted room types", src.Entries[0].Type, src.Entries[1].Type)
	}
	if want := "{\n  \"event_id\": \"$read\"\n}"; src.Entries[0].Content != want {
		t.Fatalf("fully_read content = %q, want %q", src.Entries[0].Content, want)
	}

	if _, err := svc.GetRoomAccountDataSource(ctx, ""); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("empty room error = %v, want ErrClientUnavailable", err)
	}
	if _, err := (&Service{}).GetRoomAccountDataSource(ctx, room); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("unavailable service error = %v, want ErrClientUnavailable", err)
	}
}
