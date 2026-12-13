// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	unreadSearchWorkers = 2
	unreadSearchPage    = 50
	// A finished room is searched again only after this long, in case a later
	// sync gap moved its read position out of the stored timeline again.
	unreadSearchRetry = 10 * time.Minute
)

// unreadSearch fetches older history for rooms whose read position is not
// stored, so their unread messages can be counted. The active room goes
// first, then rooms in room list order.
type unreadSearch struct {
	mu       sync.Mutex
	queue    []id.RoomID
	queued   map[id.RoomID]bool
	finished map[id.RoomID]time.Time
	workers  int
}

func (u *unreadSearch) searched(roomID id.RoomID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	at, ok := u.finished[roomID]
	return ok && time.Since(at) < unreadSearchRetry
}

func (u *unreadSearch) reset() {
	u.mu.Lock()
	u.queue, u.queued, u.finished = nil, nil, nil
	u.mu.Unlock()
}

func (s *Service) queueUnreadSearch(roomID id.RoomID) {
	u := &s.unreadSearch
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.queued[roomID] {
		return
	}
	if u.queued == nil {
		u.queued = make(map[id.RoomID]bool)
	}
	u.queued[roomID] = true
	u.queue = append(u.queue, roomID)
	if u.workers < unreadSearchWorkers {
		u.workers++
		go s.runUnreadSearch()
	}
}

func (s *Service) runUnreadSearch() {
	u := &s.unreadSearch
	for {
		roomID, ok := s.nextUnreadSearch()
		if !ok {
			return
		}
		s.searchUnread(context.Background(), roomID)
		u.mu.Lock()
		delete(u.queued, roomID)
		if u.finished == nil {
			u.finished = make(map[id.RoomID]time.Time)
		}
		u.finished[roomID] = time.Now()
		u.mu.Unlock()
		s.refreshUnreadCounts(context.Background(), []id.RoomID{roomID})
		s.notify()
	}
}

// nextUnreadSearch pops the next room, or stops the calling worker when none is left.
func (s *Service) nextUnreadSearch() (id.RoomID, bool) {
	active := s.ActiveRoom()
	sorting := make(map[id.RoomID]time.Time)
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			sorting[r.ID] = r.SortingTimestamp
		}
	})
	u := &s.unreadSearch
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.queue) == 0 {
		u.workers--
		return "", false
	}
	best := 0
	for i, roomID := range u.queue {
		if roomID == active {
			best = i
			break
		}
		if sorting[roomID].After(sorting[u.queue[best]]) {
			best = i
		}
	}
	roomID := u.queue[best]
	u.queue = slices.Delete(u.queue, best, best+1)
	return roomID, true
}

// searchUnread fetches older events until the read position is stored, history
// runs out, or unreadSearchLimit events were fetched.
func (s *Service) searchUnread(ctx context.Context, roomID id.RoomID) {
	cli := s.client
	if cli == nil || !cli.IsLoggedIn() {
		return
	}
	self := s.selfUserID()
	for fetched := 0; fetched < unreadSearchLimit; {
		resp, err := cli.PaginateServer(ctx, roomID, unreadSearchPage, false)
		if errors.Is(err, hicli.ErrPaginationAlreadyInProgress) {
			// The open room is being paginated by the user; that fills the timeline too.
			return
		} else if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch history for unread count")
			return
		}
		if roomID == s.ActiveRoom() && s.ingestPagination(roomID, resp) {
			s.notify()
		}
		fetched += len(resp.Events)
		gap, err := queryUnreadGap(ctx, s.sqlDB, roomID, self)
		if err != nil || gap.ownLocal || !gap.moreBefore || !resp.HasMore {
			return
		}
	}
}
