// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"maps"
	"slices"
	"strings"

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

// asSpaceChild returns the parts of r that a hierarchy entry carries.
func (r *Room) asSpaceChild() SpaceChildRoom {
	return SpaceChildRoom{ID: r.ID, Name: r.Name, Abbr: r.Abbr, Topic: r.Topic, AvatarMXC: r.AvatarMXC, IsSpace: r.IsSpace, ColorIndex: r.ColorIndex}
}

// asRoom returns the parts of a Room that a hierarchy entry carries.
func (c SpaceChildRoom) asRoom() Room {
	return Room{ID: c.ID, Name: c.Name, Abbr: c.Abbr, Topic: c.Topic, AvatarMXC: c.AvatarMXC, IsSpace: c.IsSpace, ColorIndex: c.ColorIndex}
}

// UnjoinedEntry is a row of the Not Joined tree, listed after its parent.
type UnjoinedEntry struct {
	SpaceChildRoom
	// Depth counts the sub-spaces between the selected space and the entry.
	Depth int
	// Parent marks a sub-space the user is already in, or invited to, listed
	// only to place the unjoined rooms below it.
	Parent bool
}

// unjoinedTreeLocked walks the selected space depth first and lists what the
// user has not joined, each space's children by name or by the space's order.
// A joined sub-space is listed only when something below it is unjoined.
// listed holds the selected space's hierarchy entries.
func (s *Store) unjoinedTreeLocked(selected id.RoomID, listed map[id.RoomID]SpaceChildRoom, byName bool) []UnjoinedEntry {
	var out []UnjoinedEntry
	placed := map[id.RoomID]struct{}{selected: {}}
	name := func(rid id.RoomID) string {
		if r := s.Rooms[rid]; r != nil {
			return r.Name
		}
		return listed[rid].Name
	}
	var walk func(parent id.RoomID, depth int)
	walk = func(parent id.RoomID, depth int) {
		children := s.sortedChildrenLocked(parent)
		if byName {
			slices.SortFunc(children, func(a, b id.RoomID) int {
				return cmp.Or(cmp.Compare(strings.ToLower(name(a)), strings.ToLower(name(b))), cmp.Compare(a, b))
			})
		}
		for _, cid := range children {
			if _, ok := placed[cid]; ok {
				continue
			}
			ch, isListed := listed[cid]
			_, invited := s.Invites[cid]
			known := s.Rooms[cid] != nil || s.LeftRooms[cid] != nil || invited
			switch {
			case known && s.listsChildrenLocked(cid):
				switch {
				case s.Rooms[cid] != nil:
					ch = s.Rooms[cid].asSpaceChild()
				case s.LeftRooms[cid] != nil:
					ch = s.LeftRooms[cid].Room.asSpaceChild()
				case !isListed:
					continue
				}
				placed[cid] = struct{}{}
				mark := len(out)
				out = append(out, UnjoinedEntry{SpaceChildRoom: ch, Depth: depth, Parent: true})
				walk(cid, depth+1)
				if len(out) == mark+1 {
					out = out[:mark]
				}
			case known || !isListed:
				// Listed elsewhere in the sidebar, or the server did not say
				// what it is.
			default:
				placed[cid] = struct{}{}
				out = append(out, UnjoinedEntry{SpaceChildRoom: ch, Depth: depth})
				if ch.IsSpace {
					walk(cid, depth+1)
				}
			}
		}
	}
	walk(selected, 0)
	return out
}
