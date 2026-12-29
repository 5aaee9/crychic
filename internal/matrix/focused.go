// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type focusedPaginateKey struct {
	roomID  id.RoomID
	forward bool
}

const (
	focusedContextLimit  = 50
	focusedPaginateLimit = 50
)

func cloneMessage(m *state.Message) *state.Message {
	if m == nil {
		return nil
	}
	cp := *m
	if len(m.Reactions) > 0 {
		cp.Reactions = append([]state.Reaction(nil), m.Reactions...)
	}
	if len(m.Receipts) > 0 {
		cp.Receipts = append([]state.Receipt(nil), m.Receipts...)
	}
	if m.ReplyTo != nil {
		ref := *m.ReplyTo
		cp.ReplyTo = &ref
	}
	return &cp
}

// spliceLiveOverlapLocked bridges focusedMsgs onto live when any event after
// minIdx already exists in live, returning the bridged slice and true if
// live was reached. Live messages are cloned so live and focused slices never
// share *state.Message pointers.
func spliceLiveOverlapLocked(focusedMsgs, live []*state.Message, minIdx int) ([]*state.Message, bool) {
	if len(live) == 0 || minIdx < 0 || minIdx >= len(focusedMsgs) {
		return focusedMsgs, false
	}
	liveIndex := make(map[id.EventID]int, len(live))
	for i, m := range live {
		if m != nil && m.EventID != "" {
			liveIndex[m.EventID] = i
		}
	}
	overlapFocused := -1
	overlapLive := -1
	for i := minIdx; i < len(focusedMsgs); i++ {
		m := focusedMsgs[i]
		if m == nil || m.EventID == "" {
			continue
		}
		if li, ok := liveIndex[m.EventID]; ok {
			overlapFocused = i
			overlapLive = li
			break
		}
	}
	if overlapFocused < 0 {
		return focusedMsgs, false
	}
	seen := make(map[id.EventID]struct{}, overlapFocused+len(live)-overlapLive)
	out := make([]*state.Message, 0, overlapFocused+len(live)-overlapLive)
	for _, m := range focusedMsgs[:overlapFocused] {
		if m == nil {
			continue
		}
		if m.EventID != "" {
			seen[m.EventID] = struct{}{}
		}
		out = append(out, m)
	}
	for _, m := range live[overlapLive:] {
		if m == nil {
			continue
		}
		if m.EventID != "" {
			if _, dup := seen[m.EventID]; dup {
				continue
			}
			seen[m.EventID] = struct{}{}
		}
		out = append(out, cloneMessage(m))
	}
	return out, true
}

// FocusMessage loads an event and its surrounding context via /context and
// installs a detached FocusedTimeline for roomID when the event is not already
// in the room's live timeline.
func (s *Service) FocusMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID) (id.EventID, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || targetEventID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	if root := s.threadRootOfEventID(ctx, roomID, targetEventID); root != "" {
		targetEventID = root
	}
	return s.focusEvent(ctx, roomID, targetEventID, false)
}

// FocusReadMarker is FocusMessage for a read marker, which may point at an
// event Crychic does not render; that resolves to the nearest rendered message.
func (s *Service) FocusReadMarker(ctx context.Context, roomID id.RoomID, markerID id.EventID) (id.EventID, bool) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || markerID == "" {
		return "", false
	}
	resolved, err := s.focusEvent(ctx, roomID, markerID, true)
	return resolved, err == nil
}

// errFocusTargetNotRendered reports a /context target that produces no
// rendered message when the caller did not ask for the nearest one.
var errFocusTargetNotRendered = errors.New("focus target is not rendered")

func (s *Service) eventTimelinePos(ctx context.Context, roomID id.RoomID, ev *database.Event) (database.TimelinePos, bool) {
	if ev == nil {
		return database.TimelinePos{}, false
	}
	if !ev.TimelinePos.IsZero() {
		return ev.TimelinePos, true
	}
	if ev.RowID == 0 || s.client == nil || s.client.DB == nil {
		return database.TimelinePos{}, false
	}
	_, pos, found, err := s.client.DB.Timeline.GetItemPosition(ctx, roomID, ev.RowID)
	if err != nil || !found {
		return database.TimelinePos{}, false
	}
	return pos, true
}

func (s *Service) convertFocusedContext(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, resp *jsoncmd.EventContextResponse) (msgs []*state.Message, resolvedTarget id.EventID, targetPos int) {
	s.timeline.putEvents(resp.RelatedEvents, resp.Before, []*database.Event{resp.Event}, resp.After)
	s.refreshThreadSummariesFor(ctx, roomID, resp.Before, []*database.Event{resp.Event}, resp.After)

	resolvedTarget = targetEventID
	if resp.Event.RelationType == event.RelReplace && resp.Event.RelatesTo != "" {
		resolvedTarget = resp.Event.RelatesTo
	}

	seen := make(map[id.EventID]struct{}, 1+len(resp.Before)+len(resp.After))
	msgs = make([]*state.Message, 0, 1+len(resp.Before)+len(resp.After))
	appendConverted := func(ev *database.Event) {
		if ev == nil {
			return
		}
		msg := s.convertEvent(ev)
		if msg == nil || msg.ThreadRoot != "" {
			return
		}
		if msg.EventID != "" {
			if _, dup := seen[msg.EventID]; dup {
				return
			}
			seen[msg.EventID] = struct{}{}
		}
		msgs = append(msgs, msg)
	}
	// Before is reverse chronological and After is chronological.
	for i := len(resp.Before) - 1; i >= 0; i-- {
		appendConverted(resp.Before[i])
	}
	targetPos = len(msgs)
	appendConverted(resp.Event)
	for _, ev := range resp.After {
		appendConverted(ev)
	}
	return msgs, resolvedTarget, targetPos
}

// focusEvent is FocusMessage's implementation. With nearest set, a target
// Crychic does not render (state, redacted, hidden) resolves to the first
// rendered message after it, else the last one before it.
func (s *Service) focusEvent(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, nearest bool) (id.EventID, error) {
	hidden := func(st *state.Store, msg *state.Message) bool {
		return !nearest && st.HideDeletedMessages && msg.IsRedacted && st.Threads[roomID][msg.EventID].Count == 0
	}
	var err error
	inLive := false
	focusLive := func(st *state.Store) {
		idx := st.MessageIndexLocked(roomID, targetEventID)
		if idx < 0 {
			return
		}
		inLive = true
		if hidden(st, st.Timelines[roomID][idx]) {
			err = mxerr.ErrHiddenDeletedMessage
			return
		}
		st.ClearFocusedTimelineLocked(roomID)
	}
	s.store.WithTrackedLock(focusLive)
	if !inLive && s.client.DB != nil {
		// Hydrate nearby cached targets within the live segment before falling
		// back to local chunks or /context.
		if page, found, pageErr := s.client.PaginateCachedToEvent(ctx, roomID, targetEventID, cachedRestoreTailLimit, cachedRestoreExtraBefore, cachedRestoreMaxEvents); pageErr == nil && found && page != nil {
			s.ingestRoomPage(roomID, page, nil)
			s.store.WithTrackedLock(focusLive)
		}
	}
	if err != nil {
		return "", err
	}
	if inLive {
		s.notify()
		return targetEventID, nil
	}

	var resp *jsoncmd.EventContextResponse
	var msgs []*state.Message
	var resolvedTarget id.EventID
	var targetIdx int
	var olderCursor, newerCursor database.TimelinePos
	var startToken, endToken string
	var historyStart, historyEnd state.HistoryStart
	localHit := false

	if s.client.DB != nil {
		localResp, hasOlder, hasNewer, found, err := s.client.GetLocalEventContext(ctx, roomID, targetEventID, focusedContextLimit)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Stringer("event_id", targetEventID).Msg("GetLocalEventContext failed")
		} else if found && localResp != nil && localResp.Event != nil {
			localMsgs, localResolved, localTargetPos := s.convertFocusedContext(ctx, roomID, targetEventID, localResp)
			localIdx := state.MessageIndexInSlice(localMsgs, localResolved)
			if localIdx < 0 && localResolved != targetEventID {
				// An m.replace event pointed at an older target outside the
				// local window; retry centered on the original message if stored.
				if origResp, origOlder, origNewer, origFound, origErr := s.client.GetLocalEventContext(ctx, roomID, localResolved, focusedContextLimit); origErr == nil && origFound && origResp != nil && origResp.Event != nil {
					localResp, hasOlder, hasNewer = origResp, origOlder, origNewer
					localMsgs, localResolved, localTargetPos = s.convertFocusedContext(ctx, roomID, localResolved, origResp)
					localIdx = state.MessageIndexInSlice(localMsgs, localResolved)
				}
			}
			usable := localIdx >= 0
			if !usable && nearest && len(localMsgs) > 0 {
				localIdx = min(localTargetPos, len(localMsgs)-1)
				localResolved = localMsgs[localIdx].EventID
				usable = true
			}
			if usable {
				localHit = true
				resp = localResp
				msgs = localMsgs
				resolvedTarget = localResolved
				targetIdx = localIdx
				olderCursor = nextPaginationCursor(localResp.Event.TimelinePos, localResp.Before)
				newerCursor = nextForwardPaginationCursor(localResp.Event.TimelinePos, localResp.After)
				historyStart = state.HistoryReached
				if hasOlder {
					historyStart = state.HistoryMore
				}
				historyEnd = state.HistoryReached
				if hasNewer {
					historyEnd = state.HistoryMore
				}
			} else if !hasOlder && !hasNewer && localResolved == targetEventID {
				return "", errFocusTargetNotRendered
			}
		}
	}

	if !localHit {
		resp, err = s.client.GetEventContext(ctx, roomID, targetEventID, focusedContextLimit)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Stringer("event_id", targetEventID).Msg("GetEventContext failed")
			return "", err
		}
		if resp == nil || resp.Event == nil {
			return "", errFocusTargetNotRendered
		}
		var targetPos int
		msgs, resolvedTarget, targetPos = s.convertFocusedContext(ctx, roomID, targetEventID, resp)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		targetIdx = state.MessageIndexInSlice(msgs, resolvedTarget)
		if targetIdx < 0 {
			if !nearest || len(msgs) == 0 {
				return "", errFocusTargetNotRendered
			}
			targetIdx = min(targetPos, len(msgs)-1)
			resolvedTarget = msgs[targetIdx].EventID
		}

		startToken = resp.Start
		endToken = resp.End
		historyStart = state.HistoryMore
		if startToken == "" {
			historyStart = state.HistoryReached
		}
		historyEnd = state.HistoryMore
		if endToken == "" {
			historyEnd = state.HistoryReached
		}
		oldestEv := resp.Event
		if len(resp.Before) > 0 {
			oldestEv = resp.Before[len(resp.Before)-1]
		}
		if pos, ok := s.eventTimelinePos(ctx, roomID, oldestEv); ok {
			olderCursor = pos
			startToken = ""
			historyStart = state.HistoryMore
		}
		newestEv := resp.Event
		if len(resp.After) > 0 {
			newestEv = resp.After[len(resp.After)-1]
		}
		if pos, ok := s.eventTimelinePos(ctx, roomID, newestEv); ok {
			newerCursor = pos
			endToken = ""
			historyEnd = state.HistoryMore
		}
	}

	if err = ctx.Err(); err != nil {
		return "", err
	}

	var missingReplies []id.EventID
	s.store.WithTrackedLock(func(st *state.Store) {
		if err = ctx.Err(); err != nil {
			return
		}
		if hidden(st, msgs[targetIdx]) {
			err = mxerr.ErrHiddenDeletedMessage
			return
		}
		if st.MessageIndexLocked(roomID, resolvedTarget) >= 0 {
			st.ClearFocusedTimelineLocked(roomID)
			return
		}
		bridged, hitLive := spliceLiveOverlapLocked(msgs, st.Timelines[roomID], targetIdx+1)
		if hitLive {
			endToken = ""
			newerCursor = database.TimelinePos{}
			historyEnd = state.HistoryReached
		}
		ft := &state.FocusedTimeline{
			TargetEventID: resolvedTarget,
			Messages:      bridged,
			StartToken:    startToken,
			EndToken:      endToken,
			OlderCursor:   state.TimelinePos{Rank: olderCursor.Rank, Seq: olderCursor.Seq},
			NewerCursor:   state.TimelinePos{Rank: newerCursor.Rank, Seq: newerCursor.Seq},
			HistoryStart:  historyStart,
			HistoryEnd:    historyEnd,
		}
		st.SetFocusedTimelineLocked(roomID, ft)
		missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
	})
	if err != nil {
		return "", err
	}

	s.notify()
	s.resolvePendingRepliesAsync(roomID, missingReplies)
	return resolvedTarget, nil
}

// PaginateFocusedOlder extends roomID's active FocusedTimeline backward using
// manual /messages pagination until at least one older rendered message is
// prepended or history start is reached.
func (s *Service) PaginateFocusedOlder(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil
	}
	if !s.timeline.claimFocused(roomID, false) {
		return nil
	}
	defer s.timeline.releaseFocused(roomID, false)

	var session uint64
	var token string
	var cursor database.TimelinePos
	var reached bool
	s.store.WithTrackedLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil {
			reached = true
			return
		}
		session = ft.Session
		token = ft.StartToken
		cursor = database.TimelinePos{Rank: ft.OlderCursor.Rank, Seq: ft.OlderCursor.Seq}
		if ft.HistoryStart == state.HistoryReached || (cursor.IsZero() && token == "") {
			reached = true
			return
		}
		ft.LoadingOlder = true
		st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
	})
	if reached {
		return nil
	}
	s.notify()
	defer func() {
		s.store.WithTrackedLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil && ft.Session == session {
				ft.LoadingOlder = false
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
		})
		s.notify()
	}()

	for {
		var pageEvents []*database.Event
		var relatedEvents []*database.Event
		var nextToken string
		var nextCursor database.TimelinePos
		var reachedStart bool

		if !cursor.IsZero() {
			resp, err := s.paginatePage(ctx, roomID, cursor, focusedPaginateLimit)
			if err != nil {
				s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedOlder chunk page failed")
				return err
			}
			if len(resp.RebalancedRanks) > 0 {
				cursor = database.RemapTimelinePos(cursor, resp.RebalancedRanks)
			}
			pageEvents = resp.Events
			relatedEvents = resp.RelatedEvents
			nextCursor = nextPaginationCursor(cursor, pageEvents)
			reachedStart = !resp.HasMore
		} else {
			resp, err := s.client.PaginateManual(ctx, roomID, "", token, mautrix.DirectionBackward, focusedPaginateLimit)
			if err != nil {
				s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedOlder failed")
				return err
			}
			pageEvents = resp.Events
			relatedEvents = resp.RelatedEvents
			nextToken = resp.NextBatch
			if len(pageEvents) > 0 {
				if pos, ok := s.eventTimelinePos(ctx, roomID, pageEvents[len(pageEvents)-1]); ok {
					nextCursor = pos
					nextToken = ""
				}
			}
			if nextCursor.IsZero() && (nextToken == "" || nextToken == token || len(pageEvents) == 0) {
				reachedStart = true
			}
		}

		s.timeline.putEvents(relatedEvents, pageEvents)
		s.refreshThreadSummariesFor(ctx, roomID, pageEvents)

		// DirectionBackward returns newest first; reverse into chronological order.
		converted := make([]*state.Message, 0, len(pageEvents))
		for i := len(pageEvents) - 1; i >= 0; i-- {
			if msg := s.convertEvent(pageEvents[i]); msg != nil && msg.ThreadRoot == "" {
				converted = append(converted, msg)
			}
		}

		var added int
		var done bool
		var missingReplies []id.EventID
		s.store.WithTrackedLock(func(st *state.Store) {
			ft := st.FocusedTimelines[roomID]
			if ft == nil || ft.Session != session {
				done = true
				return
			}
			existing := make(map[id.EventID]struct{}, len(ft.Messages))
			for _, m := range ft.Messages {
				if m != nil && m.EventID != "" {
					existing[m.EventID] = struct{}{}
				}
			}
			prefix := make([]*state.Message, 0, len(converted))
			for _, m := range converted {
				if m.EventID != "" {
					if _, dup := existing[m.EventID]; dup {
						continue
					}
					existing[m.EventID] = struct{}{}
				}
				prefix = append(prefix, m)
			}
			added = len(prefix)
			if added > 0 {
				ft.Messages = append(prefix, ft.Messages...)
			}
			if reachedStart {
				ft.StartToken = ""
				ft.OlderCursor = state.TimelinePos{}
				ft.HistoryStart = state.HistoryReached
				done = true
			} else if !nextCursor.IsZero() {
				ft.StartToken = ""
				ft.OlderCursor = state.TimelinePos{Rank: nextCursor.Rank, Seq: nextCursor.Seq}
				ft.HistoryStart = state.HistoryMore
			} else {
				ft.StartToken = nextToken
				ft.HistoryStart = state.HistoryMore
			}
			if added > 0 || done {
				ft.Rev++
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
			missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
		})
		s.resolvePendingRepliesAsync(roomID, missingReplies)
		if added > 0 || done {
			return nil
		}
		cursor = nextCursor
		token = nextToken
	}
}

// PaginateFocusedNewer extends roomID's active FocusedTimeline forward using
// manual /messages pagination until at least one newer rendered message is
// appended, the live timeline is reached, or the server reports no newer events.
func (s *Service) PaginateFocusedNewer(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil
	}
	if !s.timeline.claimFocused(roomID, true) {
		return nil
	}
	defer s.timeline.releaseFocused(roomID, true)

	var session uint64
	var token string
	var cursor database.TimelinePos
	var reached bool
	s.store.WithTrackedLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil {
			reached = true
			return
		}
		session = ft.Session
		token = ft.EndToken
		cursor = database.TimelinePos{Rank: ft.NewerCursor.Rank, Seq: ft.NewerCursor.Seq}
		if ft.HistoryEnd == state.HistoryReached || (cursor.IsZero() && token == "") {
			reached = true
			return
		}
		ft.LoadingNewer = true
		st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
	})
	if reached {
		return nil
	}
	s.notify()
	defer func() {
		s.store.WithTrackedLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil && ft.Session == session {
				ft.LoadingNewer = false
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
		})
		s.notify()
	}()

	for {
		var pageEvents []*database.Event
		var relatedEvents []*database.Event
		var nextToken string
		var nextCursor database.TimelinePos
		var reachedEnd bool

		if !cursor.IsZero() {
			resp, err := s.paginateForwardPage(ctx, roomID, cursor, focusedPaginateLimit)
			if err != nil {
				s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedNewer chunk page failed")
				return err
			}
			if len(resp.RebalancedRanks) > 0 {
				cursor = database.RemapTimelinePos(cursor, resp.RebalancedRanks)
			}
			pageEvents = resp.Events
			relatedEvents = resp.RelatedEvents
			nextCursor = nextForwardPaginationCursor(cursor, pageEvents)
			reachedEnd = !resp.HasMore
		} else {
			resp, err := s.client.PaginateManual(ctx, roomID, "", token, mautrix.DirectionForward, focusedPaginateLimit)
			if err != nil {
				s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedNewer failed")
				return err
			}
			pageEvents = resp.Events
			relatedEvents = resp.RelatedEvents
			nextToken = resp.NextBatch
			if len(pageEvents) > 0 {
				if pos, ok := s.eventTimelinePos(ctx, roomID, pageEvents[len(pageEvents)-1]); ok {
					nextCursor = pos
					nextToken = ""
				}
			}
			if nextCursor.IsZero() && (nextToken == "" || nextToken == token || len(pageEvents) == 0) {
				reachedEnd = true
			}
		}

		s.timeline.putEvents(relatedEvents, pageEvents)
		s.refreshThreadSummariesFor(ctx, roomID, pageEvents)

		// DirectionForward returns events in chronological order.
		converted := make([]*state.Message, 0, len(pageEvents))
		for _, ev := range pageEvents {
			if msg := s.convertEvent(ev); msg != nil && msg.ThreadRoot == "" {
				converted = append(converted, msg)
			}
		}

		var added int
		var done bool
		var missingReplies []id.EventID
		s.store.WithTrackedLock(func(st *state.Store) {
			ft := st.FocusedTimelines[roomID]
			if ft == nil || ft.Session != session {
				done = true
				return
			}
			existing := make(map[id.EventID]struct{}, len(ft.Messages))
			for _, m := range ft.Messages {
				if m != nil && m.EventID != "" {
					existing[m.EventID] = struct{}{}
				}
			}
			prevLen := len(ft.Messages)
			for _, m := range converted {
				if m.EventID != "" {
					if _, dup := existing[m.EventID]; dup {
						continue
					}
					existing[m.EventID] = struct{}{}
				}
				ft.Messages = append(ft.Messages, m)
			}
			var hitLive bool
			ft.Messages, hitLive = spliceLiveOverlapLocked(ft.Messages, st.Timelines[roomID], prevLen)
			added = len(ft.Messages) - prevLen

			if hitLive || reachedEnd {
				ft.EndToken = ""
				ft.NewerCursor = state.TimelinePos{}
				ft.HistoryEnd = state.HistoryReached
				done = true
			} else if !nextCursor.IsZero() {
				ft.EndToken = ""
				ft.NewerCursor = state.TimelinePos{Rank: nextCursor.Rank, Seq: nextCursor.Seq}
				ft.HistoryEnd = state.HistoryMore
			} else {
				ft.EndToken = nextToken
				ft.HistoryEnd = state.HistoryMore
			}
			if added > 0 || done {
				ft.Rev++
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
			missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
		})
		s.resolvePendingRepliesAsync(roomID, missingReplies)
		if added > 0 || done {
			return nil
		}
		cursor = nextCursor
		token = nextToken
	}
}

// ClearFocusedTimeline removes any focused context for roomID without
// emitting a separate state-change notification.
func (s *Service) ClearFocusedTimeline(roomID id.RoomID) bool {
	if s == nil || s.store == nil || roomID == "" {
		return false
	}
	var cleared bool
	s.store.WithTrackedLock(func(st *state.Store) {
		cleared = st.ClearFocusedTimelineLocked(roomID)
	})
	return cleared
}

// PromoteFocusedToLive atomically clears roomID's focused timeline once it has
// reached the live history end and topID is present in the live timeline.
func (s *Service) PromoteFocusedToLive(roomID id.RoomID, topID id.EventID) (switched, caughtUp bool) {
	if s == nil || s.store == nil || roomID == "" || topID == "" {
		return false, false
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil || ft.HistoryEnd != state.HistoryReached {
			return
		}
		live := st.Timelines[roomID]
		if len(live) == 0 || state.MessageIndexInSlice(live, topID) < 0 {
			return
		}
		latest := live[len(live)-1]
		if len(ft.Messages) > 0 && ft.Messages[len(ft.Messages)-1] != nil && latest != nil {
			caughtUp = ft.Messages[len(ft.Messages)-1].EventID == latest.EventID
		}
		st.ClearFocusedTimelineLocked(roomID)
		switched = true
	})
	return switched, caughtUp
}
