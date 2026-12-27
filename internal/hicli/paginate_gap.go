// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

// BridgeLatestGap tries to close the newest gap strictly between after and
// before using at most maxPages backward /messages calls of pageSize events
// each. When the gap closes and at most maxSpan stored events lie between after
// and before, it returns those events (oldest first) along with related events
// and receipts, any composed chunk rank remap, and bridged=true.
func (h *HiClient) BridgeLatestGap(
	ctx context.Context,
	roomID id.RoomID,
	after, before database.TimelinePos,
	maxPages, pageSize, maxSpan int,
) (*jsoncmd.PaginationResponse, map[int64]int64, bool, error) {
	if after.IsZero() || before.IsZero() || maxPages <= 0 || pageSize <= 0 || maxSpan <= 0 {
		return nil, nil, false, nil
	}
	gap, err := h.DB.Timeline.GetGapBefore(ctx, roomID, before)
	if err != nil {
		return nil, nil, false, err
	}
	if gap == nil || !gap.PrevChunk.Valid || gap.SortRank <= after.Rank {
		return nil, nil, false, nil
	}

	var rankMap map[int64]int64
	for page := 0; page < maxPages; page++ {
		resp, err := h.PaginateServer(ctx, roomID, before, pageSize, false)
		if resp != nil && len(resp.RebalancedRanks) > 0 {
			rankMap = database.ComposeRankMaps(rankMap, resp.RebalancedRanks)
			after = database.RemapTimelinePos(after, resp.RebalancedRanks)
			before = database.RemapTimelinePos(before, resp.RebalancedRanks)
		}
		if err != nil {
			return nil, rankMap, false, err
		}
		stillOpen, err := h.DB.Timeline.GetChunk(ctx, gap.ID)
		if err != nil {
			return nil, rankMap, false, err
		}
		if stillOpen == nil {
			// Verify no older unbridged gap remains between after and before.
			otherGap, err := h.DB.Timeline.GetGapBefore(ctx, roomID, before)
			if err != nil {
				return nil, rankMap, false, err
			}
			if otherGap != nil && otherGap.SortRank > after.Rank {
				return nil, rankMap, false, nil
			}
			span, err := h.DB.Timeline.GetRange(ctx, roomID, after, before, maxSpan+1)
			if err != nil {
				return nil, rankMap, false, err
			}
			if len(span) > maxSpan {
				return nil, rankMap, false, nil
			}
			for _, evt := range span {
				h.ReprocessExistingEvent(ctx, evt)
			}
			completed, err := h.completePage(ctx, roomID, &jsoncmd.PaginationResponse{
				Events:          span,
				RebalancedRanks: rankMap,
				HasMore:         true,
				FromServer:      true,
			}, false)
			return completed, rankMap, err == nil, err
		}
		if !resp.HasMore || len(resp.Events) == 0 {
			break
		}
	}
	return nil, rankMap, false, nil
}

// GetLocalEventContext loads eventID and up to limit surrounding events on each
// side from roomID's persisted timeline chunks without contacting the server.
// When eventID is not stored in timeline_item, found is false.
func (h *HiClient) GetLocalEventContext(
	ctx context.Context,
	roomID id.RoomID,
	eventID id.EventID,
	limit int,
) (resp *jsoncmd.EventContextResponse, hasOlder, hasNewer, found bool, err error) {
	if roomID == "" || eventID == "" || limit <= 0 {
		return nil, false, false, false, nil
	}
	dbEvt, err := h.DB.Event.GetByID(ctx, roomID, eventID)
	if err != nil || dbEvt == nil {
		return nil, false, false, false, err
	}
	_, pos, inTimeline, err := h.DB.Timeline.GetItemPosition(ctx, roomID, dbEvt.RowID)
	if err != nil || !inTimeline {
		return nil, false, false, false, err
	}
	dbEvt.TimelinePos = pos
	h.ReprocessExistingEvent(ctx, dbEvt)

	before, err := h.DB.Timeline.Get(ctx, roomID, limit, pos)
	if err != nil {
		return nil, false, false, false, fmt.Errorf("failed to load local context before event: %w", err)
	}
	after, err := h.DB.Timeline.GetAfter(ctx, roomID, limit, pos)
	if err != nil {
		return nil, false, false, false, fmt.Errorf("failed to load local context after event: %w", err)
	}
	for _, evt := range before {
		h.ReprocessExistingEvent(ctx, evt)
	}
	for _, evt := range after {
		h.ReprocessExistingEvent(ctx, evt)
	}

	hasOlder = len(before) >= limit
	if !hasOlder {
		gapBefore, err := h.DB.Timeline.GetGapBefore(ctx, roomID, pos)
		if err != nil {
			return nil, false, false, false, fmt.Errorf("failed to check older gap for local context: %w", err)
		}
		hasOlder = gapBefore != nil
	}
	hasNewer = len(after) >= limit
	if !hasNewer {
		gapAfter, err := h.DB.Timeline.GetGapAfter(ctx, roomID, pos)
		if err != nil {
			return nil, false, false, false, fmt.Errorf("failed to check newer gap for local context: %w", err)
		}
		hasNewer = gapAfter != nil
	}

	allEvents := make([]*database.Event, 1, 1+len(before)+len(after))
	allEvents[0] = dbEvt
	allEvents = append(allEvents, before...)
	allEvents = append(allEvents, after...)
	related, err := h.collectRelatedEvents(ctx, allEvents)
	if err != nil {
		return nil, false, false, false, err
	}
	if err := h.DB.Event.FillReactionCounts(ctx, roomID, allEvents); err != nil {
		return nil, false, false, false, fmt.Errorf("failed to fill reaction counts: %w", err)
	}
	return &jsoncmd.EventContextResponse{
		Event:         dbEvt,
		Before:        before,
		After:         after,
		RelatedEvents: related,
	}, hasOlder, hasNewer, true, nil
}

// PaginateForward reads up to limit events strictly after after (oldest first),
// serving from local timeline chunks before fetching and stitching across the
// next gap from the server.
func (h *HiClient) PaginateForward(ctx context.Context, roomID id.RoomID, after database.TimelinePos, limit int) (*jsoncmd.PaginationResponse, error) {
	if after.IsZero() || limit <= 0 {
		return &jsoncmd.PaginationResponse{Events: []*database.Event{}, HasMore: false}, nil
	}
	evts, err := h.DB.Timeline.GetAfter(ctx, roomID, limit, after)
	if err != nil {
		return nil, err
	}
	if len(evts) > 0 {
		for _, evt := range evts {
			h.ReprocessExistingEvent(ctx, evt)
		}
		hasMore := true
		if len(evts) < limit {
			gapAfter, err := h.DB.Timeline.GetGapAfter(ctx, roomID, after)
			if err != nil {
				return nil, err
			}
			hasMore = gapAfter != nil
		}
		return h.completePage(ctx, roomID, &jsoncmd.PaginationResponse{Events: evts, HasMore: hasMore}, !hasMore)
	}
	resp, err := h.PaginateServerForward(ctx, roomID, after, limit)
	if err != nil {
		return nil, err
	}
	return h.completePage(ctx, roomID, resp, !resp.HasMore)
}

// PaginateServerForward fetches up to limit events forward across the nearest
// gap after after, appends them to the chunk before the gap, and closes the gap
// when an event from a newer stored chunk is reached.
func (h *HiClient) PaginateServerForward(ctx context.Context, roomID id.RoomID, after database.TimelinePos, limit int) (*jsoncmd.PaginationResponse, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(context.Canceled)
	h.paginationInterrupterLock.Lock()
	if _, alreadyPaginating := h.paginationInterrupter[roomID]; alreadyPaginating {
		h.paginationInterrupterLock.Unlock()
		return nil, ErrPaginationAlreadyInProgress
	}
	h.paginationInterrupter[roomID] = cancel
	h.paginationInterrupterLock.Unlock()
	defer func() {
		h.paginationInterrupterLock.Lock()
		delete(h.paginationInterrupter, roomID)
		h.paginationInterrupterLock.Unlock()
	}()

	room, err := h.DB.Room.Get(ctx, roomID)
	if err != nil {
		return nil, fmt.Errorf("failed to get room from database: %w", err)
	} else if room == nil {
		return nil, fmt.Errorf("not in room %s", roomID)
	}

	gap, err := h.DB.Timeline.GetGapAfter(ctx, roomID, after)
	if err != nil {
		return nil, fmt.Errorf("failed to find forward timeline gap: %w", err)
	}
	if gap == nil {
		return &jsoncmd.PaginationResponse{Events: []*database.Event{}, HasMore: false}, nil
	}

	fromToken := gap.NextBatch
	var resp *mautrix.RespMessages
	if fromToken == "" {
		latestID, err := h.DB.Timeline.GetLatestEventIDBefore(ctx, roomID, gap.SortRank)
		if err != nil {
			return nil, fmt.Errorf("failed to find event before forward gap: %w", err)
		}
		if latestID == "" {
			return &jsoncmd.PaginationResponse{Events: []*database.Event{}, HasMore: false}, nil
		}
		filter := &mautrix.FilterPart{LazyLoadMembers: true}
		ctxResp, err := h.Client.Context(ctx, roomID, latestID, filter, limit)
		if err != nil {
			return nil, fmt.Errorf("failed to bootstrap forward gap token: %w", err)
		}
		if ctxResp == nil {
			return &jsoncmd.PaginationResponse{Events: []*database.Event{}, HasMore: false}, nil
		}
		if len(ctxResp.EventsAfter) > 0 {
			resp = &mautrix.RespMessages{
				End:   ctxResp.End,
				Chunk: ctxResp.EventsAfter,
			}
		} else if ctxResp.End != "" {
			fromToken = ctxResp.End
		} else {
			return &jsoncmd.PaginationResponse{Events: []*database.Event{}, HasMore: false}, nil
		}
	}

	if resp == nil {
		resp, err = h.Client.Messages(ctx, roomID, fromToken, "", mautrix.DirectionForward, nil, limit)
	}
	if err != nil {
		if archived, _ := h.DB.Room.IsArchived(ctx, roomID); archived && errors.Is(err, mautrix.MForbidden) {
			return &jsoncmd.PaginationResponse{}, nil
		}
		return nil, fmt.Errorf("failed to get forward messages from server: %w", err)
	}
	if resp == nil {
		return &jsoncmd.PaginationResponse{Events: []*database.Event{}, FromServer: true}, nil
	}
	zerolog.Ctx(ctx).Debug().
		Int("event_count", len(resp.Chunk)).
		Str("start", resp.Start).
		Str("end", resp.End).
		Msg("Got forward pagination response from server")

	events := make([]*database.Event, 0, len(resp.Chunk))
	wakeupSessionRequests := false
	hasMore := resp.End != ""
	var rebalancedRanks map[int64]int64
	paginationTxn := func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rebalancedRanks = nil
		liveGap, err := h.DB.Timeline.GetChunk(ctx, gap.ID)
		if err != nil {
			return fmt.Errorf("failed to reload forward timeline gap: %w", err)
		}
		if liveGap == nil {
			return ErrTimelineReset
		}
		events = events[:0]
		eventRowIDs := make([]database.EventRowID, 0, len(resp.Chunk))
		decryptionQueue := make(map[id.SessionID]*database.SessionRequest)
		gapClosed := false
		for _, evt := range resp.Chunk {
			dbEvt, err := h.processEvent(ctx, evt, room.LazyLoadSummary, decryptionQueue, true)
			if err != nil {
				return err
			}
			_, pos, exists, err := h.DB.Timeline.GetItemPosition(ctx, roomID, dbEvt.RowID)
			if err != nil {
				return fmt.Errorf("failed to check if event exists in timeline: %w", err)
			}
			if exists {
				if pos.Rank > liveGap.SortRank {
					// Reached a newer stored chunk: the gap is bridged forward.
					gapClosed = true
					break
				}
				continue
			}
			events = append(events, dbEvt)
			eventRowIDs = append(eventRowIDs, dbEvt.RowID)
		}
		wakeupSessionRequests = len(decryptionQueue) > 0
		for _, entry := range decryptionQueue {
			if err := h.DB.SessionRequest.Put(ctx, entry); err != nil {
				return fmt.Errorf("failed to save session request for %s: %w", entry.SessionID, err)
			}
		}
		if len(events) > 0 {
			if err := h.DB.Event.FillReactionCounts(ctx, roomID, events); err != nil {
				return fmt.Errorf("failed to fill reaction counts: %w", err)
			}
		}
		if len(eventRowIDs) > 0 {
			target, rankMap, err := h.DB.Timeline.EnsureItemsBeforeGap(ctx, roomID, liveGap)
			if err != nil {
				return fmt.Errorf("failed to find chunk before gap: %w", err)
			}
			rebalancedRanks = database.ComposeRankMaps(rebalancedRanks, rankMap)
			tuples, err := h.DB.Timeline.AppendToChunk(ctx, roomID, target, eventRowIDs)
			if err != nil {
				return fmt.Errorf("failed to append events to timeline chunk: %w", err)
			}
			byRow := make(map[database.EventRowID]database.TimelinePos, len(tuples))
			for _, t := range tuples {
				byRow[t.Event] = t.Timeline
			}
			for _, evt := range events {
				evt.TimelinePos = byRow[evt.RowID]
			}
		}
		if gapClosed || resp.End == "" || resp.End == fromToken || len(resp.Chunk) == 0 {
			hasMore = liveGap.NextChunk.Valid
			if err := h.DB.Timeline.DeleteChunk(ctx, liveGap.ID); err != nil {
				return fmt.Errorf("failed to close forward timeline gap: %w", err)
			}
		} else {
			hasMore = true
			if err := h.DB.Timeline.UpdateGapNextBatch(ctx, liveGap.ID, resp.End); err != nil {
				return fmt.Errorf("failed to update forward timeline gap token: %w", err)
			}
		}
		return nil
	}
	err = h.withEventDecryptionLock(ctx, "", false, func(ctx context.Context) error {
		return h.DB.DoTxn(ctx, nil, paginationTxn)
	})
	if err == nil {
		if len(rebalancedRanks) > 0 && h.EventHandler != nil {
			h.EventHandler(&jsoncmd.TimelineRebalanced{
				RoomID:  roomID,
				RankMap: rebalancedRanks,
			})
		}
		if wakeupSessionRequests {
			h.WakeupRequestQueue()
		}
	}
	return &jsoncmd.PaginationResponse{
		Events:          events,
		RebalancedRanks: rebalancedRanks,
		HasMore:         hasMore,
		FromServer:      true,
	}, err
}
