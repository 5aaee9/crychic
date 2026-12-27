// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"sync"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

const maxReplyMisses = 512

// timeline holds the events rooms show, which rooms are loaded, and what is
// being fetched for them. mu is a leaf: it may be taken under the store lock,
// and no other lock is taken while it is held.
type timeline struct {
	mu     sync.Mutex
	events *eventLRU
	// loaded holds the rooms whose members and newest messages are in memory.
	loaded map[id.RoomID]bool
	recent *roomLRU
	// turns queues the requests for older history of each room.
	turns map[id.RoomID][]paginationWaiter
	// older and focused hold the rooms PaginateOlder and the focused timeline
	// are loading more history of.
	older         map[id.RoomID]bool
	focused       map[focusedPaginateKey]bool
	replyFetching map[id.EventID]bool
	replyMisses   map[id.EventID]bool
	// sentReceipts holds the last receipt sent per room, thread and type.
	sentReceipts map[receiptKey]id.EventID

	// search, prune and saves have locks of their own. Clearing history holds
	// prune.mutMu around everything it does, so mu is only taken inside it.
	search historySearch
	prune  historyPruner
	saves  readSaves
}

func (t *timeline) lock() {
	t.mu.Lock()
	if t.events != nil {
		return
	}
	t.events = newEventLRU(maxCachedEvents)
	t.loaded = make(map[id.RoomID]bool)
	t.recent = newRoomLRU(maxLoadedRoomsInMemory)
	t.turns = make(map[id.RoomID][]paginationWaiter)
	t.older = make(map[id.RoomID]bool)
	t.focused = make(map[focusedPaginateKey]bool)
	t.replyFetching = make(map[id.EventID]bool)
	t.replyMisses = make(map[id.EventID]bool)
	t.sentReceipts = make(map[receiptKey]id.EventID)
}

func (t *timeline) event(rowID database.EventRowID) *database.Event {
	t.lock()
	defer t.mu.Unlock()
	return t.events.Get(rowID)
}

func (t *timeline) eventByID(eventID id.EventID) *database.Event {
	t.lock()
	defer t.mu.Unlock()
	return t.events.GetByID(eventID)
}

// eventWithEdit returns the event eventID and its last edit, each nil when it
// is not cached.
func (t *timeline) eventWithEdit(eventID id.EventID) (ev, edit *database.Event) {
	t.lock()
	defer t.mu.Unlock()
	ev = t.events.GetByID(eventID)
	if ev != nil && ev.LastEditRowID != 0 {
		edit = t.events.Get(ev.LastEditRowID)
	}
	return ev, edit
}

func (t *timeline) putEvents(groups ...[]*database.Event) {
	t.lock()
	defer t.mu.Unlock()
	t.putEventsLocked(groups...)
}

func (t *timeline) putEventsLocked(groups ...[]*database.Event) {
	for _, evts := range groups {
		for _, ev := range evts {
			if ev != nil {
				t.events.Put(ev.RowID, ev)
			}
		}
	}
}

// applySync caches the events a sync brought for roomID and reports whether
// the room is still loaded. A reset leaves a gap before the new events, so the
// room has to load again.
func (t *timeline) applySync(roomID id.RoomID, evts []*database.Event, reset bool) (loaded bool) {
	t.lock()
	defer t.mu.Unlock()
	t.putEventsLocked(evts)
	if reset {
		delete(t.loaded, roomID)
	}
	return t.loaded[roomID]
}

func (t *timeline) remapRanks(roomID id.RoomID, rankMap map[int64]int64) {
	if roomID == "" || len(rankMap) == 0 {
		return
	}
	t.lock()
	defer t.mu.Unlock()
	t.events.remapRoomRanks(roomID, rankMap)
}

func (t *timeline) markRedacted(eventID, redactionID id.EventID) {
	if eventID == "" || redactionID == "" {
		return
	}
	t.lock()
	defer t.mu.Unlock()
	ev := t.events.GetByID(eventID)
	if ev == nil || ev.RedactedBy != "" {
		return
	}
	cp := *ev
	cp.RedactedBy = redactionID
	t.events.Put(cp.RowID, &cp)
}

// open marks roomID loaded and most recently used. It returns the rooms to
// evict, never pinned, and whether roomID was loaded before.
func (t *timeline) open(roomID, pinned id.RoomID) (evicted []id.RoomID, already bool) {
	t.lock()
	defer t.mu.Unlock()
	evicted = t.recent.Touch(roomID, pinned)
	already = t.loaded[roomID]
	t.loaded[roomID] = true
	return evicted, already
}

// unload makes rooms load again when they are next opened.
func (t *timeline) unload(rooms ...id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	for _, roomID := range rooms {
		delete(t.loaded, roomID)
	}
}

// leave drops rooms the user left from the loaded ones.
func (t *timeline) leave(rooms []id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	for _, roomID := range rooms {
		delete(t.loaded, roomID)
		t.recent.Remove(roomID)
	}
}

// forget drops roomID's events and the receipts sent in it.
func (t *timeline) forget(roomID id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	t.events.removeRoom(roomID)
	for key := range t.sentReceipts {
		if key.room == roomID {
			delete(t.sentReceipts, key)
		}
	}
}

// clearRoom drops roomID's events and makes it load again.
func (t *timeline) clearRoom(roomID id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	delete(t.loaded, roomID)
	t.events.removeRoom(roomID)
}

// clearRooms drops all events and makes every room load again.
func (t *timeline) clearRooms() {
	t.lock()
	defer t.mu.Unlock()
	clear(t.loaded)
	t.events.Clear()
}

// removeEvents drops the events of rooms, which stay loaded.
func (t *timeline) removeEvents(rooms []id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	for _, roomID := range rooms {
		t.events.removeRoom(roomID)
	}
}

// clear drops everything but the running requests' turns, which their owners
// give back.
func (t *timeline) clear() {
	t.lock()
	defer t.mu.Unlock()
	clear(t.loaded)
	clear(t.older)
	t.recent.Clear()
	t.events.Clear()
	clear(t.replyFetching)
	clear(t.replyMisses)
	clear(t.sentReceipts)
}

type paginationWaiter struct {
	foreground bool
	ready      chan struct{}
}

// acquireTurn waits until the caller may request older history of roomID. The
// head owns the room until its page is committed. Insert foreground requests
// before queued searches, never before the current owner.
func (t *timeline) acquireTurn(ctx context.Context, roomID id.RoomID, foreground bool) (func(), error) {
	w := paginationWaiter{foreground, make(chan struct{})}
	t.lock()
	q := t.turns[roomID]
	i := len(q)
	if foreground && len(q) > 1 {
		for i > 1 && !q[i-1].foreground {
			i--
		}
	}
	t.turns[roomID] = slices.Insert(q, i, w)
	if i == 0 {
		close(w.ready)
	}
	t.mu.Unlock()

	release := func() {
		t.lock()
		defer t.mu.Unlock()
		q := t.turns[roomID]
		i := slices.Index(q, w)
		q = slices.Delete(q, i, i+1)
		if len(q) == 0 {
			delete(t.turns, roomID)
			return
		}
		t.turns[roomID] = q
		if i == 0 {
			close(q[0].ready)
		}
	}
	select {
	case <-ctx.Done():
	case <-w.ready:
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (t *timeline) claimOlder(roomID id.RoomID) bool {
	t.lock()
	defer t.mu.Unlock()
	if t.older[roomID] {
		return false
	}
	t.older[roomID] = true
	return true
}

func (t *timeline) releaseOlder(roomID id.RoomID) {
	t.lock()
	defer t.mu.Unlock()
	delete(t.older, roomID)
}

func (t *timeline) claimFocused(roomID id.RoomID, forward bool) bool {
	t.lock()
	defer t.mu.Unlock()
	k := focusedPaginateKey{roomID: roomID, forward: forward}
	if t.focused[k] {
		return false
	}
	t.focused[k] = true
	return true
}

func (t *timeline) releaseFocused(roomID id.RoomID, forward bool) {
	t.lock()
	defer t.mu.Unlock()
	delete(t.focused, focusedPaginateKey{roomID: roomID, forward: forward})
}

// claimReplies returns the events of eventIDs to fetch: those neither being
// fetched nor known to be missing.
func (t *timeline) claimReplies(eventIDs []id.EventID) []id.EventID {
	t.lock()
	defer t.mu.Unlock()
	var claimed []id.EventID
	for _, eventID := range eventIDs {
		if eventID == "" || t.replyFetching[eventID] || t.replyMisses[eventID] {
			continue
		}
		t.replyFetching[eventID] = true
		claimed = append(claimed, eventID)
	}
	return claimed
}

// finishReply ends the fetch of eventID, caching ev when it was found.
func (t *timeline) finishReply(eventID id.EventID, ev *database.Event) {
	t.lock()
	defer t.mu.Unlock()
	delete(t.replyFetching, eventID)
	if ev != nil {
		t.events.Put(ev.RowID, ev)
	}
}

// missReply ends the fetch of eventID, which is not asked for again.
func (t *timeline) missReply(eventID id.EventID) {
	t.lock()
	defer t.mu.Unlock()
	delete(t.replyFetching, eventID)
	if len(t.replyMisses) >= maxReplyMisses {
		clear(t.replyMisses)
	}
	t.replyMisses[eventID] = true
}

// claimReceipt records that the receipt for eventID is sent as key, and
// reports whether it was not the last one sent.
func (t *timeline) claimReceipt(key receiptKey, eventID id.EventID) bool {
	t.lock()
	defer t.mu.Unlock()
	if t.sentReceipts[key] == eventID {
		return false
	}
	t.sentReceipts[key] = eventID
	return true
}

// dropReceipt undoes claimReceipt after sending failed, unless a newer
// receipt was sent since.
func (t *timeline) dropReceipt(key receiptKey, eventID id.EventID) {
	t.lock()
	defer t.mu.Unlock()
	if t.sentReceipts[key] == eventID {
		delete(t.sentReceipts, key)
	}
}
