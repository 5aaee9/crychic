// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

func TestRoomDetailsShowsRoomAccountData(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{}, nil
	})
	a.getRoomAccountDataFn = func(_ context.Context, roomID id.RoomID) (*matrix.AccountDataSource, error) {
		if roomID != room {
			t.Errorf("room account data requested for %s", roomID)
		}
		return &matrix.AccountDataSource{Entries: []matrix.AccountDataEntry{
			{Type: "m.fully_read", Content: "{\n  \"event_id\": \"$read\"\n}"},
			{Type: "m.tag", Content: "{\n  \"tags\": {}\n}"},
		}}, nil
	}
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Room", Abbr: "R"})
		a.detailsRoom.Set(room)
	})
	app.Settle()
	app.Press(`role:dialog >> text:"Advanced"`)
	app.Settle()
	requireTexts(t, app, "Room State", "Room Account Data")

	app.Press(`role:dialog >> text:"Room Account Data"`)
	waitUntil(t, app, "room account data listed", func() bool { return slices.Contains(app.Texts(), "m.fully_read") })
	requireTexts(t, app, "m.tag")

	app.Press(`id:room-account-data-source-list >> text:"m.fully_read"`)
	app.Settle()
	if d, _ := modalPayload[*sourceDoc](a, "source-doc"); d == nil || d.Title != "m.fully_read" || d.Body != "{\n  \"event_id\": \"$read\"\n}" {
		t.Fatalf("source dialog = %+v", d)
	}
	a.dismissModal("source-doc")
	a.dismissModal("room-account-data-source")
	a.detailsRoom.Set("")
	app.Settle()
}
