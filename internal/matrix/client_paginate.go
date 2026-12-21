// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
	"slices"
	"sync"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/id"
)

type paginationWaiter struct {
	foreground bool
	ready      chan struct{}
}

// The head owns the room until its page is committed. Insert foreground
// requests before queued searches, never before the current owner.
func (s *Service) acquireRoomPagination(ctx context.Context, roomID id.RoomID, foreground bool) (func(), error) {
	w := paginationWaiter{foreground, make(chan struct{})}
	s.mu.Lock()
	q := s.paginationQueue[roomID]
	i := len(q)
	if foreground && len(q) > 1 {
		for i > 1 && !q[i-1].foreground {
			i--
		}
	}
	s.paginationQueue[roomID] = slices.Insert(q, i, w)
	if i == 0 {
		close(w.ready)
	}
	s.mu.Unlock()

	release := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		q := s.paginationQueue[roomID]
		i := slices.Index(q, w)
		q = slices.Delete(q, i, i+1)
		if len(q) == 0 {
			delete(s.paginationQueue, roomID)
			return
		}
		s.paginationQueue[roomID] = q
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

func (s *Service) paginatePage(ctx context.Context, roomID id.RoomID, cursor database.TimelineRowID, limit int) (*jsoncmd.PaginationResponse, error) {
	release, err := s.acquireRoomPagination(ctx, roomID, true)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.client.Paginate(ctx, roomID, cursor, limit, false)
}

func (s *Service) evictInactiveRooms(roomIDs []id.RoomID) {
	if len(roomIDs) == 0 {
		return
	}
	s.mu.Lock()
	for _, rid := range roomIDs {
		delete(s.loadedRooms, rid)
		s.dropMemberNamesLocked(rid)
		delete(s.thirdPartyInvites, rid)
		delete(s.exchangedThirdPartyTokens, rid)
		delete(s.powerLevels, rid)
		delete(s.createEvents, rid)
		delete(s.botCommands, rid)
	}
	s.mu.Unlock()

	active := s.ActiveRoom()
	s.store.WithLock(func(st *state.Store) {
		for _, rid := range roomIDs {
			if rid == active {
				continue
			}
			delete(st.Members, rid)
			st.MembersRev[rid]++
			trimTimelineHeadLocked(st, rid, maxInactiveTimelineMsgs)
			st.DropThreadsLocked(rid)
		}
	})
}

// EnsureRoomLoaded hydrates room member state and timeline messages from hicli's
// local matrix.db first (instant, zero network wait), and only fetches the full
// member list from the server if hicli hasn't cached it yet (HasMemberList == false).
func (s *Service) EnsureRoomLoaded(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	s.mu.Lock()
	pinned := s.activeRoom
	evicted := s.roomLRU.Touch(roomID, pinned)
	already := s.loadedRooms[roomID]
	s.loadedRooms[roomID] = true
	s.mu.Unlock()

	if len(evicted) > 0 {
		s.evictInactiveRooms(evicted)
	}
	left := s.store.IsLeftRoom(roomID)
	if already {
		if !left {
			go s.fetchRoomPresence(context.Background(), roomID)
		}
		return
	}

	var members func(*state.Store)
	if evts, err := s.client.GetRoomState(ctx, roomID, true, false, false); err == nil && len(evts) > 0 {
		members = s.prepareRoomState(roomID, evts)
	}
	if left {
		if members != nil {
			s.store.WithLock(members)
			s.notify()
		}
		if err := s.PaginateOlder(ctx, roomID); err != nil {
			s.mu.Lock()
			delete(s.loadedRooms, roomID)
			s.mu.Unlock()
		}
		return
	}
	// Publish the local snapshot before starting any network fallback.
	release, err := s.acquireRoomPagination(ctx, roomID, true)
	if err != nil {
		s.mu.Lock()
		delete(s.loadedRooms, roomID)
		s.mu.Unlock()
		return
	}
	pins, havePins := s.readRoomPins(ctx, roomID)
	page, err := s.client.PaginateCached(ctx, roomID, 0, 50)
	s.ingestRoomPage(roomID, page, func(st *state.Store) {
		if members != nil {
			members(st)
		}
		if havePins {
			pins.apply(st, roomID)
		}
	})
	if unsent, uErr := s.client.DB.Event.GetUnsentByRoom(ctx, roomID); uErr != nil {
		s.log.Warn().Err(uErr).Stringer("room_id", roomID).Msg("Failed to load unsent messages")
	} else {
		for _, ev := range unsent {
			s.ingestSingleEvent(roomID, ev)
		}
	}
	release()
	s.notify()
	if len(pins.missing) > 0 {
		go s.resolveMissingPinnedEvents(roomID, pins.missing)
	}
	var wg sync.WaitGroup
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to load cached timeline")
	} else if page == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := s.paginatePage(ctx, roomID, 0, 50)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to paginate room")
				return
			}
			if s.ingestPagination(roomID, resp) {
				s.notify()
			}
		}()
	}

	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err != nil || dbRoom == nil || !dbRoom.HasMemberList {
		wg.Add(1)
		go func() {
			defer wg.Done()
			evts, err := s.client.GetRoomState(ctx, roomID, true, true, false)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch room members")
				return
			}
			s.ingestRoomState(roomID, evts)
			s.notify()
		}()
	}

	wg.Wait()
	go s.fetchRoomPresence(context.Background(), roomID)
}

// earliestTimelineRowID returns the smallest non-zero TimelineRowID in msgs.
// Back-paginated messages in hicli use negative TimelineRowIDs, so both
// negative and positive values must be considered.
func earliestTimelineRowID(msgs []*state.Message) (database.TimelineRowID, bool) {
	var minID database.TimelineRowID
	var found bool
	for _, m := range msgs {
		if m != nil && m.TimelineRowID != 0 {
			id := database.TimelineRowID(m.TimelineRowID)
			if !found || id < minID {
				minID = id
				found = true
			}
		}
	}
	return minID, found
}

// nextPaginationCursor returns the smallest TimelineRowID among cursor and evts.
// Events the timeline does not render count too: hicli serves everything below
// the cursor from its local timeline before asking the server, so a cursor at
// the oldest rendered message would return the same unrendered events forever.
func nextPaginationCursor(cursor database.TimelineRowID, evts []*database.Event) database.TimelineRowID {
	for _, ev := range evts {
		if ev != nil && ev.TimelineRowID != 0 && (cursor == 0 || ev.TimelineRowID < cursor) {
			cursor = ev.TimelineRowID
		}
	}
	return cursor
}

// PaginateOlder loads older history until at least one older message is
// rendered or history is complete. The chat list asks again only once a new
// earliest message appears, so stopping earlier would stall it.
func (s *Service) PaginateOlder(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || roomID == "" || !s.client.IsLoggedIn() {
		return nil
	}
	s.mu.Lock()
	if s.paginating[roomID] {
		s.mu.Unlock()
		return nil
	}
	s.paginating[roomID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.paginating, roomID)
		s.mu.Unlock()
	}()

	var reached bool
	var earliest database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			reached = r.HistoryStart == state.HistoryReached
		}
		earliest, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return nil
	}

	s.store.WithLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			r.LoadingOlder = true
		}
	})
	s.notify()

	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if r := st.TimelineRoomLocked(roomID); r != nil {
				r.LoadingOlder = false
			}
		})
		s.notify()
	}()

	cursor := earliest
	for {
		resp, err := s.paginatePage(ctx, roomID, cursor, 40)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("PaginateOlder failed")
			return err
		}
		s.ingestPagination(roomID, resp)
		var newEarliest database.TimelineRowID
		var newHasMin bool
		s.store.WithRLock(func(st *state.Store) {
			newEarliest, newHasMin = earliestTimelineRowID(st.Timelines[roomID])
		})
		if !resp.HasMore || (newHasMin && (!hasMin || newEarliest < earliest)) {
			return nil
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
}

// LoadMessageContext paginates older messages in roomID until targetEventID is
// present in the room's loaded timeline or no older history remains.
func (s *Service) LoadMessageContext(ctx context.Context, roomID id.RoomID, targetEventID id.EventID) bool {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || targetEventID == "" {
		return false
	}
	if root := s.threadRootOfEventID(ctx, roomID, targetEventID); root != "" {
		targetEventID = root
	}

	targetLoaded := func() bool {
		var found bool
		s.store.WithRLock(func(st *state.Store) {
			found = st.MessageIndexLocked(roomID, targetEventID) >= 0
		})
		return found
	}
	if targetLoaded() {
		return true
	}
	var reached bool
	var cursor database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			reached = r.HistoryStart == state.HistoryReached
		}
		cursor, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return false
	}

	const maxPages = 12
	for page := 0; page < maxPages; page++ {
		resp, err := s.paginatePage(ctx, roomID, cursor, 50)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Stringer("target_event_id", targetEventID).Msg("Failed to load message context")
			return false
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
		if targetLoaded() {
			return true
		}
		if !resp.HasMore {
			return false
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
	return false
}
