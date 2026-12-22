// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/roomstate"
)

// testRoomState returns the state of rooms with these members, without a
// database behind it.
func testRoomState(members map[id.RoomID]map[id.UserID]roomstate.Member) *roomstate.Cache {
	c := roomstate.New(func() *hicli.HiClient { return nil })
	for roomID, metas := range members {
		for uid, meta := range metas {
			c.SetMember(roomID, uid, meta, false)
		}
	}
	return c
}
