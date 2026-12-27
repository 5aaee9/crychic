// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	historySearchWorkers = 2
	historySearchPage    = 50
	// A finished room is searched again only after this long, in case a later
	// sync gap moved its read position out of the stored timeline again.
	historySearchRetry = 10 * time.Minute
)

// historySearch fetches older history for rooms whose read position or latest
// message is not stored, so their unread messages can be counted and their
// preview shown. The active room goes first, then rooms in room list order.
type historySearch struct {
	mu       sync.Mutex
	queue    []id.RoomID
	queued   map[id.RoomID]bool
	finished map[id.RoomID]time.Time
	workers  int
	// ctx ends the session's searches; reset cancels it before the database closes.
	ctx     context.Context
	cancel  context.CancelFunc
	running sync.WaitGroup
	// closed rejects searches between reset and the next session's database,
	// since sync events of the ending session may still arrive.
	closed bool
}

// open accepts searches again once a session's database is open.
func (u *historySearch) open() {
	u.mu.Lock()
	u.closed = false
	u.mu.Unlock()
}

func (u *historySearch) searched(roomID id.RoomID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	at, ok := u.finished[roomID]
	return ok && time.Since(at) < historySearchRetry
}

// resetHistorySearch stops all searches and waits for them, so the database can be closed.
func (s *Service) resetHistorySearch() {
	u := &s.timeline.search
	u.mu.Lock()
	if u.cancel != nil {
		u.cancel()
	}
	u.queue, u.queued, u.finished = nil, nil, nil
	u.ctx, u.cancel = nil, nil
	u.workers = 0
	u.closed = true
	u.mu.Unlock()
	warn := time.AfterFunc(5*time.Second, func() { s.log.Warn().Msg("Still waiting for history searches to stop") })
	defer warn.Stop()
	u.running.Wait()
}

func (s *Service) queueHistorySearch(roomID id.RoomID) {
	u := &s.timeline.search
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.queued[roomID] {
		return
	}
	if u.queued == nil {
		u.queued = make(map[id.RoomID]bool)
	}
	u.queued[roomID] = true
	u.queue = append(u.queue, roomID)
	if u.ctx == nil {
		u.ctx, u.cancel = context.WithCancel(context.Background())
	}
	if u.workers < historySearchWorkers {
		u.workers++
		u.running.Add(1)
		go s.runHistorySearch(u.ctx)
	}
}

func (s *Service) runHistorySearch(ctx context.Context) {
	u := &s.timeline.search
	defer u.running.Done()
	for {
		roomID, ok := s.nextHistorySearch(ctx)
		if !ok {
			return
		}
		finished := s.searchHistory(ctx, roomID)
		if ctx.Err() != nil {
			return
		}
		u.mu.Lock()
		delete(u.queued, roomID)
		if finished {
			if u.finished == nil {
				u.finished = make(map[id.RoomID]time.Time)
			}
			u.finished[roomID] = time.Now()
		}
		u.mu.Unlock()
		s.refreshUnreadCounts(ctx, []id.RoomID{roomID})
		s.notify()
	}
}

// nextHistorySearch pops the next room, or stops the calling worker when none
// is left or its session ended.
func (s *Service) nextHistorySearch(ctx context.Context) (id.RoomID, bool) {
	active := s.ActiveRoom()
	sorting := make(map[id.RoomID]time.Time)
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			sorting[r.ID] = r.SortingTimestamp
		}
	})
	u := &s.timeline.search
	u.mu.Lock()
	defer u.mu.Unlock()
	if ctx != u.ctx {
		// reset already dropped this session's worker count.
		return "", false
	}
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

// searchHistory fetches older events until the read position and a message to
// preview are stored, history runs out, or historySearchLimit events were fetched.
//
// It reports false when a sync replaced the room's timeline mid-search, which
// cancels hicli's pagination; the next unread refresh queues the room again.
func (s *Service) searchHistory(ctx context.Context, roomID id.RoomID) (finished bool) {
	cli := s.client
	if cli == nil || !cli.IsLoggedIn() {
		return true
	}
	self := s.selfUserID()
	for fetched := 0; fetched < historySearchLimit; {
		release, err := s.timeline.acquireTurn(ctx, roomID, false)
		if err != nil {
			return false
		}
		resp, err := cli.PaginateServer(ctx, roomID, database.TimelinePos{}, historySearchPage, false)
		release()
		if errors.Is(err, hicli.ErrPaginationAlreadyInProgress) {
			// The open room is being paginated by the user; that fills the timeline too.
			return true
		} else if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			return false
		} else if err != nil {
			if ctx.Err() == nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch older history")
			}
			return true
		}
		if roomID == s.ActiveRoom() && s.canIngestHistorySearchPage(ctx, roomID, resp) && s.ingestPagination(roomID, resp) {
			s.notify()
		}
		fetched += len(resp.Events)
		gap, err := queryUnreadGap(ctx, s.sqlDB, roomID, self)
		if err != nil || !gap.moreBefore || !resp.HasMore {
			return true
		}
		previewRow, err := latestMainMessageRowID(ctx, s.sqlDB, roomID, s.hideDeletedMessages())
		if err != nil || (previewRow != 0 && !gap.needsUnreadSearch()) {
			return true
		}
	}
	return true
}

// canIngestHistorySearchPage reports whether resp adjoins the oldest persisted
// message currently in roomID's in-memory timeline, so ingesting it cannot
// skip stored local events or mark HistoryReached prematurely.
func (s *Service) canIngestHistorySearchPage(ctx context.Context, roomID id.RoomID, resp *jsoncmd.PaginationResponse) bool {
	if resp == nil {
		return false
	}
	var earliest database.TimelinePos
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		earliest, hasMin = earliestTimelinePos(st.Timelines[roomID])
	})
	if !hasMin {
		return true
	}
	evts, err := s.client.DB.Timeline.Get(ctx, roomID, 1, earliest)
	if err != nil {
		return false
	}
	if len(resp.Events) == 0 {
		return len(evts) == 0
	}
	var newest database.TimelinePos
	for _, ev := range resp.Events {
		if ev != nil && !ev.TimelinePos.IsZero() && (newest.IsZero() || ev.TimelinePos.After(newest)) {
			newest = ev.TimelinePos
		}
	}
	if newest.IsZero() {
		return false
	}
	return len(evts) > 0 && !evts[0].TimelinePos.After(newest)
}
