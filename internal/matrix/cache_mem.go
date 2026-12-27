// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/lru"

	"crychic/internal/state"
)

const (
	maxCachedEvents         = 2048
	maxLoadedRoomsInMemory  = 16
	maxInactiveTimelineMsgs = 30
	maxActiveTimelineMsgs   = 600
)

// trimTimelineHeadLocked drops roomID's oldest messages beyond limit. The
// dropped ones become older history the room can load again.
func trimTimelineHeadLocked(st *state.Store, roomID id.RoomID, limit int) {
	tl := st.Timelines[roomID]
	if len(tl) <= limit {
		return
	}
	trimmed := make([]*state.Message, limit)
	copy(trimmed, tl[len(tl)-limit:])
	st.Timelines[roomID] = trimmed
	st.TimelineRev[roomID]++
	if r := st.TimelineRoomLocked(roomID); r != nil {
		r.HistoryStart = state.HistoryMore
	}
}

// eventLRU is a bounded O(1) LRU cache for recent database.Event lookups
// indexed by both RowID and EventID. timeline.mu guards it.
//
// The RowID index is the shared lru.Cache; the EventID index is a plain
// secondary map onto the same entries, kept in sync here. Eviction
// through the RowID cache does not consult the secondary map, so a
// stale EventID entry can outlive its RowID entry: GetByID verifies the
// element still resolves to the same event ID through the primary index
// and drops it otherwise.
type eventLRU struct {
	cache     *lru.Cache[database.EventRowID, *database.Event]
	byEventID map[id.EventID]database.EventRowID
}

func newEventLRU(capacity int) *eventLRU {
	return &eventLRU{
		cache:     lru.New[database.EventRowID, *database.Event](capacity),
		byEventID: make(map[id.EventID]database.EventRowID),
	}
}

func (c *eventLRU) Put(rowID database.EventRowID, ev *database.Event) {
	if ev == nil || rowID == 0 {
		return
	}
	// A replaced event may carry a different ID; drop the old secondary
	// entry pointing at this row.
	if old, ok := c.cache.Peek(rowID); ok && old.ID != "" && old.ID != ev.ID {
		if c.byEventID[old.ID] == rowID {
			delete(c.byEventID, old.ID)
		}
	}
	c.cache.Put(rowID, ev, 0)
	if ev.ID != "" {
		c.byEventID[ev.ID] = rowID
	}
}

func (c *eventLRU) Get(rowID database.EventRowID) *database.Event {
	ev, _ := c.cache.Get(rowID)
	return ev
}

func (c *eventLRU) GetByID(eventID id.EventID) *database.Event {
	if eventID == "" {
		return nil
	}
	rowID, ok := c.byEventID[eventID]
	if !ok {
		return nil
	}
	ev, ok := c.cache.Get(rowID)
	if !ok || ev.ID != eventID {
		delete(c.byEventID, eventID)
		return nil
	}
	return ev
}

func (c *eventLRU) remapRoomRanks(rid id.RoomID, rankMap map[int64]int64) {
	if len(rankMap) == 0 {
		return
	}
	for rowID, ev := range c.cache.All() {
		if ev == nil || ev.RoomID != rid || ev.TimelinePos.IsZero() {
			continue
		}
		if newRank, ok := rankMap[ev.TimelinePos.Rank]; ok && newRank != ev.TimelinePos.Rank {
			cp := *ev
			cp.TimelinePos.Rank = newRank
			c.cache.Put(rowID, &cp, 0)
		}
	}
}

func (c *eventLRU) removeRoom(rid id.RoomID) {
	for rowID, ev := range c.cache.All() {
		if ev.RoomID == rid {
			delete(c.byEventID, ev.ID)
			c.cache.Remove(rowID)
		}
	}
}

func (c *eventLRU) Clear() {
	c.cache.Clear()
	clear(c.byEventID)
}

// roomLRU tracks recently hydrated rooms so inactive rooms can be evicted
// from RAM while keeping the active room pinned. timeline.mu guards it.
type roomLRU struct {
	cache *lru.Cache[id.RoomID, struct{}]
}

func newRoomLRU(capacity int) *roomLRU {
	return &roomLRU{cache: lru.New[id.RoomID, struct{}](capacity)}
}

// Touch marks roomID as most recently used and returns any rooms that should
// be evicted to stay within capacity (never evicting pinned).
func (r *roomLRU) Touch(roomID, pinned id.RoomID) []id.RoomID {
	if roomID == "" {
		return nil
	}
	return r.cache.Touch(roomID, pinned)
}

func (r *roomLRU) Remove(roomID id.RoomID) {
	r.cache.Remove(roomID)
}

func (r *roomLRU) Clear() {
	r.cache.Clear()
}
