// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"maps"
	"slices"

	"maunium.net/go/mautrix/id"
)

// A space the user has not joined has no synced state, so what it lists comes
// from the hierarchy of a space above it.

// hierarchyChildrenLocked returns what a cached hierarchy lists below the
// space spaceID and their orders. ok is false when no hierarchy lists
// children for it.
func (s *Store) hierarchyChildrenLocked(spaceID id.RoomID) (children []id.RoomID, orders map[id.RoomID]string, ok bool) {
	for _, root := range slices.Sorted(maps.Keys(s.SpaceHierarchy)) {
		h := s.SpaceHierarchy[root]
		if children, ok := h.Children[spaceID]; ok {
			return children, h.Orders[spaceID], true
		}
	}
	return nil, nil, false
}

// childrenLocked returns what spaceID lists and their orders: from its synced
// state when the user has joined it, else from a cached hierarchy.
func (s *Store) childrenLocked(spaceID id.RoomID) ([]id.RoomID, map[id.RoomID]string) {
	if s.joinedSpaceLocked(spaceID) {
		return s.SpaceEdges[spaceID], s.SpaceChildOrders[spaceID]
	}
	children, orders, _ := s.hierarchyChildrenLocked(spaceID)
	return children, orders
}

// listsChildrenLocked reports whether roomID is a space whose children are
// known, joined or not.
func (s *Store) listsChildrenLocked(roomID id.RoomID) bool {
	if s.joinedSpaceLocked(roomID) {
		return true
	}
	_, _, ok := s.hierarchyChildrenLocked(roomID)
	return ok
}

// asRoom returns the parts of a Room that a hierarchy entry carries.
func (c SpaceChildRoom) asRoom() Room {
	return Room{ID: c.ID, Name: c.Name, Abbr: c.Abbr, Topic: c.Topic, AvatarMXC: c.AvatarMXC, IsSpace: c.IsSpace, ColorIndex: c.ColorIndex}
}
