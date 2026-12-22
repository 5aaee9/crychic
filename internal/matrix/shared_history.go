// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"maunium.net/go/mautrix/id"
)

// HistorySharing says whether keys for messages in a room may be shared with
// members invited later (MSC4268).
type HistorySharing struct {
	// Shared is true in an encrypted room whose history visibility lets
	// invited members read earlier messages.
	Shared bool
	// EventID is the history visibility event that decided Shared, empty when
	// the room has none.
	EventID id.EventID
}

// RoomHistorySharing reports whether messages sent in roomID now may later be
// readable by members invited after them. Only encrypted rooms qualify: their
// keys follow invites only when the history is shared, while other rooms show
// their history to whoever the server lets read it.
func (s *Service) RoomHistorySharing(roomID id.RoomID) HistorySharing {
	if s == nil || roomID == "" || !s.isRoomEncrypted(context.Background(), roomID) {
		return HistorySharing{}
	}
	hv, ok := s.roomState.HistoryVisibility(roomID)
	if !ok {
		return HistorySharing{}
	}
	// A room without the event has the spec's default, shared.
	return HistorySharing{Shared: hv.value == "" || hv.value.SharedHistory(), EventID: hv.eventID}
}
