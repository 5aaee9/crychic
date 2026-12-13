// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"maps"
	"slices"

	"maunium.net/go/mautrix/event"
)

// userTagGroups groups rooms by their user-defined tags. A room with several
// tags appears in each group; server notice rooms stay in their own section.
func userTagGroups(rooms []*Room, order RoomOrder) []TagGroup {
	byTag := map[event.RoomTag][]*Room{}
	for _, r := range rooms {
		if r.IsServerNotice() {
			continue
		}
		for tag := range r.Tags {
			if tag.IsUserDefined() {
				byTag[tag] = append(byTag[tag], r)
			}
		}
	}
	groups := make([]TagGroup, 0, len(byTag))
	for tag, rs := range byTag {
		slices.SortFunc(rs, func(a, b *Room) int {
			return cmp.Or(compareTagOrder(a.Tags[tag], b.Tags[tag]), order.compare(a, b))
		})
		groups = append(groups, TagGroup{Tag: tag, Rooms: rs})
	}
	slices.SortFunc(groups, func(a, b TagGroup) int { return cmp.Compare(a.Tag, b.Tag) })
	return groups
}

// UserTags returns every user-defined tag on a joined room, sorted.
func (s *Store) UserTags() []event.RoomTag {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[event.RoomTag]struct{}{}
	for _, r := range s.Rooms {
		for tag := range r.Tags {
			if tag.IsUserDefined() {
				seen[tag] = struct{}{}
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// compareTagOrder sorts by the m.tag order, lowest first, with rooms that
// have no valid order after the rest.
func compareTagOrder(a, b event.TagMetadata) int {
	ao, aErr := a.Order.Float64()
	bo, bErr := b.Order.Float64()
	switch {
	case aErr != nil && bErr != nil:
		return 0
	case aErr != nil:
		return 1
	case bErr != nil:
		return -1
	}
	return cmp.Compare(ao, bo)
}
