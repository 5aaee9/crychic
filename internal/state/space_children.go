// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"slices"

	"maunium.net/go/mautrix/id"
)

// sortedChildrenLocked returns the children of spaceID in the space's order.
func (s *Store) sortedChildrenLocked(spaceID id.RoomID) []id.RoomID {
	children := slices.Clone(s.SpaceEdges[spaceID])
	orders := s.SpaceChildOrders[spaceID]
	slices.SortFunc(children, func(a, b id.RoomID) int {
		ao, aHas := orders[a]
		bo, bHas := orders[b]
		return compareSpaceOrder(ao, aHas, a, bo, bHas, b)
	})
	return children
}

// spaceChildRanksLocked numbers what spaceID lists, however deeply nested, in
// the space's order: each space's children by their order, with a joined
// sub-space's own children right after it.
func (s *Store) spaceChildRanksLocked(spaceID id.RoomID) map[id.RoomID]int {
	ranks := make(map[id.RoomID]int)
	visited := map[id.RoomID]struct{}{spaceID: {}}
	var walk func(id.RoomID)
	walk = func(cur id.RoomID) {
		for _, cid := range s.sortedChildrenLocked(cur) {
			if _, ok := ranks[cid]; !ok {
				ranks[cid] = len(ranks)
			}
			if _, seen := visited[cid]; !seen && s.joinedSpaceLocked(cid) {
				visited[cid] = struct{}{}
				walk(cid)
			}
		}
	}
	walk(spaceID)
	return ranks
}

// SpaceChildSiblings returns the joined children of spaceID that the room
// sidebar lists alongside childID, in the space's order, and childID's index
// among them. Joined sub-spaces are listed with each other and joined rooms
// with each other. The index is -1 when spaceID does not list childID or the
// user has not joined it.
func (s *Store) SpaceChildSiblings(spaceID, childID id.RoomID) ([]SpaceOrderItem, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, joined := s.Rooms[childID]; !joined {
		return nil, -1
	}
	isSpace := s.joinedSpaceLocked(childID)
	orders := s.SpaceChildOrders[spaceID]
	var items []SpaceOrderItem
	index := -1
	for _, cid := range s.sortedChildrenLocked(spaceID) {
		if _, joined := s.Rooms[cid]; !joined || cid == spaceID || s.joinedSpaceLocked(cid) != isSpace {
			continue
		}
		if cid == childID {
			index = len(items)
		}
		order, has := orders[cid]
		items = append(items, SpaceOrderItem{RoomID: cid, Order: order, HasOrder: has})
	}
	if index < 0 {
		return nil, -1
	}
	return items, index
}
