// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
	"slices"
	"sync"
	"time"

	"crychic/internal/hicli/database"

	"maunium.net/go/mautrix/id"
)

func (s *Service) paginatePage(ctx context.Context, roomID id.RoomID, cursor database.TimelinePos, limit int) (*jsoncmd.PaginationResponse, error) {
	release, err := s.timeline.acquireTurn(ctx, roomID, true)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.client.Paginate(ctx, roomID, cursor, limit, false)
}

func (s *Service) paginateForwardPage(ctx context.Context, roomID id.RoomID, cursor database.TimelinePos, limit int) (*jsoncmd.PaginationResponse, error) {
	release, err := s.timeline.acquireTurn(ctx, roomID, true)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.client.PaginateForward(ctx, roomID, cursor, limit)
}

func (s *Service) evictInactiveRooms(roomIDs []id.RoomID) {
	if len(roomIDs) == 0 {
		return
	}
	s.timeline.unload(roomIDs...)
	s.roomState.Evict(roomIDs)

	active := s.ActiveRoom()
	s.store.WithTrackedLock(func(st *state.Store) {
		for _, rid := range roomIDs {
			if rid == active {
				continue
			}
			if _, had := st.Members[rid]; had {
				delete(st.Members, rid)
				st.MembersRev[rid]++
				st.MarkRoomDirtyLocked(rid, state.DomainMembers)
			}
			trimTimelineHeadLocked(st, rid, maxInactiveTimelineMsgs)
			st.ClearFocusedTimelineLocked(rid)
			st.DropThreadsLocked(rid)
		}
	})
}

const (
	cachedRestoreTailLimit   = 50
	cachedRestoreExtraBefore = 25
	cachedRestoreMaxEvents   = 400
	cachedRestoreUnreadMin   = 8
)

func (s *Service) storeHasTimelineEvent(roomID id.RoomID, eventID id.EventID) bool {
	if eventID == "" {
		return false
	}
	found := false
	s.store.WithRLock(func(st *state.Store) {
		found = st.MessageIndexLocked(roomID, eventID) >= 0
	})
	return found
}

// restoreAnchorTarget returns the saved scroll anchor or unread watermark that
// roomID will restore to on entry, or "" when opening at the live bottom.
func (s *Service) restoreAnchorTarget(roomID id.RoomID) id.EventID {
	var target id.EventID
	s.store.WithRLock(func(st *state.Store) {
		pos, ok := st.ReadPositions[roomID]
		if !ok {
			return
		}
		if pos.ScrollAnchorID != "" {
			target = pos.ScrollAnchorID
			return
		}
		if unread, lastRead := st.UnreadSummaryLocked(roomID); unread >= cachedRestoreUnreadMin {
			if lastRead != "" {
				target = lastRead
			} else {
				target = pos.EventID
			}
		}
	})
	return target
}

// EnsureRoomLoaded hydrates room member state and timeline messages from hicli's
// local matrix.db first (instant, zero network wait), and only fetches the full
// member list from the server if hicli hasn't cached it yet (HasMemberList == false).
func (s *Service) EnsureRoomLoaded(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	evicted, already := s.timeline.open(roomID, s.ActiveRoom())
	if len(evicted) > 0 {
		s.evictInactiveRooms(evicted)
	}
	left := s.store.IsLeftRoom(roomID)
	targetID := s.restoreAnchorTarget(roomID)
	if already {
		if !left && targetID != "" && !s.storeHasTimelineEvent(roomID, targetID) {
			if release, err := s.timeline.acquireTurn(ctx, roomID, true); err == nil {
				if page, found, err := s.client.PaginateCachedToEvent(ctx, roomID, targetID, cachedRestoreTailLimit, cachedRestoreExtraBefore, cachedRestoreMaxEvents); err == nil && found && page != nil {
					s.ingestRoomPage(roomID, page, nil)
					s.notify()
				}
				release()
			}
		}
		if !left {
			go s.presence.FetchRoom(context.Background(), roomID)
		}
		return
	}

	var members func(*state.Store)
	if evts, err := s.client.GetRoomState(ctx, roomID, true, false, false); err == nil && len(evts) > 0 {
		members = s.prepareRoomState(roomID, evts)
	}
	if left {
		if members != nil {
			s.store.WithTrackedLock(members)
			s.notify()
		}
		if err := s.PaginateOlder(ctx, roomID); err != nil {
			s.timeline.unload(roomID)
		}
		return
	}
	// Publish the local snapshot before starting any network fallback.
	release, err := s.timeline.acquireTurn(ctx, roomID, true)
	if err != nil {
		s.timeline.unload(roomID)
		return
	}
	pins, havePins := s.readRoomPins(ctx, roomID)
	page, _, err := s.client.PaginateCachedToEvent(ctx, roomID, targetID, cachedRestoreTailLimit, cachedRestoreExtraBefore, cachedRestoreMaxEvents)
	s.ingestRoomPage(roomID, page, func(st *state.Store) {
		if members != nil {
			members(st)
		}
		if havePins {
			pins.apply(st, roomID)
		}
	})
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
			resp, err := s.paginatePage(ctx, roomID, database.TimelinePos{}, 50)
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
	go s.presence.FetchRoom(context.Background(), roomID)
}

// unsentMessages returns the local echoes of roomID that were never sent,
// oldest first. Rooms the user left show none.
func (s *Service) unsentMessages(roomID id.RoomID) []*state.Message {
	if s.client == nil || s.client.DB == nil || s.store.IsLeftRoom(roomID) {
		return nil
	}
	evts, err := s.client.DB.Event.GetUnsentByRoom(context.Background(), roomID)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to load unsent messages")
		return nil
	}
	var msgs []*state.Message
	for _, ev := range evts {
		if msg := s.convertEvent(ev); msg != nil {
			msgs = append(msgs, msg)
		}
	}
	return msgs
}

// showUnsentLocked adds the messages of unsent that roomID's loaded history
// reaches. An older one would stay the earliest message while pages load below
// it, and the chat list asks for more only once the earliest message changes.
func showUnsentLocked(st *state.Store, roomID id.RoomID, unsent []*state.Message, hasMore bool) {
	if len(unsent) == 0 {
		return
	}
	var reached time.Time
	if hasMore {
		found := false
		for _, m := range st.Timelines[roomID] {
			if m != nil && !m.TimelinePos.IsZero() {
				reached, found = m.Timestamp, true
				break
			}
		}
		if !found {
			return
		}
	}
	shown := false
	for _, msg := range unsent {
		// The loaded copy is newer than the stored one while a send is retried.
		loaded := slices.ContainsFunc(st.Timelines[roomID], func(m *state.Message) bool {
			return m != nil && m.TransactionID == msg.TransactionID
		})
		if loaded || msg.Timestamp.Before(reached) {
			continue
		}
		st.UpsertMessageLocked(roomID, msg)
		shown = true
	}
	if shown {
		updateRoomPreviewFromTimelineLocked(st, roomID)
	}
}

// latestTimelinePos returns the largest non-zero TimelinePos in msgs.
func latestTimelinePos(msgs []*state.Message) (database.TimelinePos, bool) {
	var maxPos database.TimelinePos
	var found bool
	for _, m := range msgs {
		if m != nil && !m.TimelinePos.IsZero() {
			pos := database.TimelinePos{Rank: m.TimelinePos.Rank, Seq: m.TimelinePos.Seq}
			if !found || pos.After(maxPos) {
				maxPos = pos
				found = true
			}
		}
	}
	return maxPos, found
}

// earliestTimelinePos returns the smallest non-zero TimelinePos in msgs.
// Back-paginated messages in hicli use negative Seq values, so both negative
// and positive values must be considered.
func earliestTimelinePos(msgs []*state.Message) (database.TimelinePos, bool) {
	var minPos database.TimelinePos
	var found bool
	for _, m := range msgs {
		if m != nil && !m.TimelinePos.IsZero() {
			pos := database.TimelinePos{Rank: m.TimelinePos.Rank, Seq: m.TimelinePos.Seq}
			if !found || pos.Before(minPos) {
				minPos = pos
				found = true
			}
		}
	}
	return minPos, found
}

// nextPaginationCursor returns the smallest TimelinePos among cursor and evts.
// Events the timeline does not render count too: hicli serves everything below
// the cursor from its local timeline before asking the server, so a cursor at
// the oldest rendered message would return the same unrendered events forever.
func nextPaginationCursor(cursor database.TimelinePos, evts []*database.Event) database.TimelinePos {
	for _, ev := range evts {
		if ev != nil && !ev.TimelinePos.IsZero() && (cursor.IsZero() || ev.TimelinePos.Before(cursor)) {
			cursor = ev.TimelinePos
		}
	}
	return cursor
}

// nextForwardPaginationCursor returns the largest TimelinePos among cursor and evts.
func nextForwardPaginationCursor(cursor database.TimelinePos, evts []*database.Event) database.TimelinePos {
	for _, ev := range evts {
		if ev != nil && !ev.TimelinePos.IsZero() && (cursor.IsZero() || ev.TimelinePos.After(cursor)) {
			cursor = ev.TimelinePos
		}
	}
	return cursor
}

// ReloadTimeline clears roomID's local timeline cache and fetches the latest
// page from the homeserver's /messages endpoint in topological order.
func (s *Service) ReloadTimeline(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || roomID == "" || !s.client.IsLoggedIn() {
		return nil
	}
	release, err := s.timeline.acquireTurn(ctx, roomID, true)
	if err != nil {
		return err
	}
	defer release()

	resp, err := s.client.Paginate(ctx, roomID, database.TimelinePos{}, 50, true)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("ReloadTimeline failed")
		return err
	}
	s.ingestRoomPage(roomID, resp, func(st *state.Store) {
		delete(st.Timelines, roomID)
		st.ClearFocusedTimelineLocked(roomID)
		st.TimelineRev[roomID]++
		if r := st.TimelineRoomLocked(roomID); r != nil {
			r.HistoryStart = state.HistoryUnknown
		}
	})
	s.notify()
	return nil
}

// PaginateOlder loads older history until at least one older message is
// rendered or history is complete. The chat list asks again only once a new
// earliest message appears, so stopping earlier would stall it.
func (s *Service) PaginateOlder(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || roomID == "" || !s.client.IsLoggedIn() {
		return nil
	}
	if !s.timeline.claimOlder(roomID) {
		return nil
	}
	defer s.timeline.releaseOlder(roomID)

	var reached bool
	var earliest database.TimelinePos
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			reached = r.HistoryStart == state.HistoryReached
		}
		earliest, hasMin = earliestTimelinePos(st.Timelines[roomID])
	})
	if hasMin && reached {
		return nil
	}

	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			r.LoadingOlder = true
			st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
		}
	})
	s.notify()

	defer func() {
		s.store.WithTrackedLock(func(st *state.Store) {
			if r := st.TimelineRoomLocked(roomID); r != nil {
				r.LoadingOlder = false
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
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
		if len(resp.RebalancedRanks) > 0 {
			earliest = database.RemapTimelinePos(earliest, resp.RebalancedRanks)
			cursor = database.RemapTimelinePos(cursor, resp.RebalancedRanks)
		}
		s.ingestPagination(roomID, resp)
		var newEarliest database.TimelinePos
		var newHasMin bool
		s.store.WithRLock(func(st *state.Store) {
			newEarliest, newHasMin = earliestTimelinePos(st.Timelines[roomID])
		})
		if !resp.HasMore || (newHasMin && (!hasMin || newEarliest.Before(earliest))) {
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
	var cursor database.TimelinePos
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			reached = r.HistoryStart == state.HistoryReached
		}
		cursor, hasMin = earliestTimelinePos(st.Timelines[roomID])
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
		if len(resp.RebalancedRanks) > 0 {
			cursor = database.RemapTimelinePos(cursor, resp.RebalancedRanks)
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
