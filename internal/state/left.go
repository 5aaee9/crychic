// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"slices"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type LeftRoom struct {
	Room
	Membership event.Membership
	Sender     id.UserID
	Reason     string
	LeftAt     time.Time
}

func (s *Store) IsLeftRoom(rid id.RoomID) bool {
	var left bool
	s.WithRLock(func(st *Store) { left = st.LeftRooms[rid] != nil })
	return left
}

func (s *Store) LeftRoomList() []LeftRoom {
	var rooms []LeftRoom
	s.WithRLock(func(st *Store) {
		for _, r := range st.LeftRooms {
			rooms = append(rooms, *r)
		}
	})
	slices.SortFunc(rooms, func(a, b LeftRoom) int { return cmp.Or(b.LeftAt.Compare(a.LeftAt), cmp.Compare(a.ID, b.ID)) })
	return rooms
}

func (s *Store) TimelineRoomLocked(rid id.RoomID) *Room {
	if left := s.LeftRooms[rid]; left != nil {
		return &left.Room
	}
	return s.Rooms[rid]
}
