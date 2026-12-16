// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/slidingsync"
)

func TestCallMemberSyncAndRestore(t *testing.T) {
	if !slices.ContainsFunc(slidingLazyWildcardState, func(m slidingsync.StateMatcher) bool {
		return m.Type != nil && *m.Type == StateCallMember.Type && m.StateKey == nil
	}) {
		t.Fatal("missing wildcard call membership")
	}
	h, ctx, _ := leftClient(t)
	for _, sliding := range []bool{false, true} {
		var evt event.Event
		if err := json.Unmarshal([]byte(`{"type":"org.matrix.msc3401.call.member","sender":"@a:x","state_key":"_@a:x_D_m.call","origin_server_ts":100,"content":{"application":"m.call","device_id":"D"}}`), &evt); err != nil {
			t.Fatal(err)
		}
		evt.ID = "$v3"
		joined := &mautrix.SyncJoinedRoom{}
		joined.Timeline.Events = []*event.Event{&evt}
		if sliding {
			evt.ID = "$sliding"
			resp, _ := slidingsync.ToRespSync(&slidingsync.Response{Rooms: map[id.RoomID]*slidingsync.RoomResult{sendTestRoom: {RequiredState: []*event.Event{&evt}}}}, "")
			joined = resp.Rooms.Join[sendTestRoom]
		}
		if err := h.processSyncJoinedRoom(ctx, sendTestRoom, joined, nil); err != nil {
			t.Fatal(err)
		}
		room, err := h.DB.Room.Get(ctx, sendTestRoom)
		if err != nil {
			t.Fatal(err)
		}
		restored := h.getInitialSyncRoom(ctx, room)
		row := restored.State[StateCallMember][evt.GetStateKey()]
		if row == 0 || len(restored.Events) == 0 || restored.Events[0].ID != evt.ID || restored.Events[0].RowID != row {
			t.Fatalf("not restored: %s", evt.ID)
		}
	}
}
