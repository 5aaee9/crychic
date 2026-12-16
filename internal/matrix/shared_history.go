// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"time"

	"crychic/internal/hicli/database"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// historyVisibility is a room's current m.room.history_visibility.
type historyVisibility struct {
	value   event.HistoryVisibility
	eventID id.EventID
}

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

func parseHistoryVisibility(ev *database.Event) historyVisibility {
	if ev == nil {
		return historyVisibility{}
	}
	var c event.HistoryVisibilityEventContent
	_ = json.Unmarshal(ev.Content, &c)
	return historyVisibility{value: c.HistoryVisibility, eventID: ev.ID}
}

func (s *Service) cacheHistoryVisibilityLocked(roomID id.RoomID, hv historyVisibility) {
	if s.historyVisibility == nil {
		s.historyVisibility = make(map[id.RoomID]historyVisibility)
	}
	s.historyVisibility[roomID] = hv
}

// roomHistoryVisibility returns roomID's history visibility, reading the local
// database once for rooms sync has not reported it for yet.
func (s *Service) roomHistoryVisibility(roomID id.RoomID) (historyVisibility, bool) {
	s.mu.Lock()
	hv, ok := s.historyVisibility[roomID]
	s.mu.Unlock()
	if ok {
		return hv, true
	}
	if s.client == nil || s.client.DB == nil {
		return historyVisibility{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateHistoryVisibility, "")
	if err != nil {
		return historyVisibility{}, false
	}
	hv = parseHistoryVisibility(evt)
	s.mu.Lock()
	if cached, ok := s.historyVisibility[roomID]; ok {
		hv = cached
	} else {
		s.cacheHistoryVisibilityLocked(roomID, hv)
	}
	s.mu.Unlock()
	return hv, true
}

// RoomHistorySharing reports whether messages sent in roomID now may later be
// readable by members invited after them. Only encrypted rooms qualify: their
// keys follow invites only when the history is shared, while other rooms show
// their history to whoever the server lets read it.
func (s *Service) RoomHistorySharing(roomID id.RoomID) HistorySharing {
	if s == nil || roomID == "" || !s.isRoomEncrypted(context.Background(), roomID) {
		return HistorySharing{}
	}
	hv, ok := s.roomHistoryVisibility(roomID)
	if !ok {
		return HistorySharing{}
	}
	// A room without the event has the spec's default, shared.
	return HistorySharing{Shared: hv.value == "" || hv.value.SharedHistory(), EventID: hv.eventID}
}
