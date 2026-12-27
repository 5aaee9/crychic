// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"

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
			})
			return completed, rankMap, err == nil, err
		}
		if !resp.HasMore || len(resp.Events) == 0 {
			break
		}
	}
	return nil, rankMap, false, nil
}
