// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"
)

func scanTimelineChunk(row dbutil.Scannable) (*TimelineChunk, error) {
	var c TimelineChunk
	var prevBatch, nextBatch sql.NullString
	err := row.Scan(&c.ID, &c.RoomID, &c.PrevChunk, &c.NextChunk, &c.Kind, &prevBatch, &nextBatch, &c.SortRank)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.PrevBatch = prevBatch.String
	c.NextBatch = nextBatch.String
	return &c, nil
}

func (tq *TimelineQuery) GetChunk(ctx context.Context, chunkID int64) (*TimelineChunk, error) {
	return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE id = $1
	`, chunkID))
}

func (tq *TimelineQuery) GetHeadChunk(ctx context.Context, roomID id.RoomID) (*TimelineChunk, error) {
	return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE room_id = $1
		ORDER BY sort_rank ASC
		LIMIT 1
	`, roomID))
}

func (tq *TimelineQuery) GetTailChunk(ctx context.Context, roomID id.RoomID) (*TimelineChunk, error) {
	return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE room_id = $1
		ORDER BY sort_rank DESC
		LIMIT 1
	`, roomID))
}

// GetGapBefore returns the newest gap chunk strictly before before.Rank, or the
// newest gap chunk in roomID when before is zero.
func (tq *TimelineQuery) GetGapBefore(ctx context.Context, roomID id.RoomID, before TimelinePos) (*TimelineChunk, error) {
	if before.IsZero() {
		return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
			SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
			FROM timeline_chunk
			WHERE room_id = $1 AND kind = 1
			ORDER BY sort_rank DESC
			LIMIT 1
		`, roomID))
	}
	return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE room_id = $1 AND kind = 1 AND sort_rank < $2
		ORDER BY sort_rank DESC
		LIMIT 1
	`, roomID, before.Rank))
}

// HasAnyChunks reports whether roomID has at least one stored timeline chunk.
func (tq *TimelineQuery) HasAnyChunks(ctx context.Context, roomID id.RoomID) (bool, error) {
	var exists bool
	err := tq.GetDB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM timeline_chunk WHERE room_id = $1)`, roomID).Scan(&exists)
	return exists, err
}

// HasAnyItems reports whether roomID has at least one stored timeline item.
func (tq *TimelineQuery) HasAnyItems(ctx context.Context, roomID id.RoomID) (bool, error) {
	var exists bool
	err := tq.GetDB().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM timeline_item WHERE room_id = $1)`, roomID).Scan(&exists)
	return exists, err
}

func (tq *TimelineQuery) insertChunk(ctx context.Context, roomID id.RoomID, prev, next sql.NullInt64, kind int, prevBatch string, sortRank int64) (*TimelineChunk, error) {
	var idVal int64
	err := tq.GetDB().QueryRow(ctx, `
		INSERT INTO timeline_chunk (room_id, prev_chunk, next_chunk, kind, prev_batch, sort_rank)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, roomID, prev, next, kind, dbutil.StrPtr(prevBatch), sortRank).Scan(&idVal)
	if err != nil {
		return nil, err
	}
	if prev.Valid {
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET next_chunk = $1 WHERE id = $2`, idVal, prev.Int64); err != nil {
			return nil, err
		}
	}
	if next.Valid {
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET prev_chunk = $1 WHERE id = $2`, idVal, next.Int64); err != nil {
			return nil, err
		}
	}
	return &TimelineChunk{
		ID:        idVal,
		RoomID:    roomID,
		PrevChunk: prev,
		NextChunk: next,
		Kind:      kind,
		PrevBatch: prevBatch,
		SortRank:  sortRank,
	}, nil
}

// GetGapAfter returns the oldest gap chunk strictly after after.Rank, or nil
// when after is zero or no gap follows it.
func (tq *TimelineQuery) GetGapAfter(ctx context.Context, roomID id.RoomID, after TimelinePos) (*TimelineChunk, error) {
	if after.IsZero() {
		return nil, nil
	}
	return scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE room_id = $1 AND kind = 1 AND sort_rank > $2
		ORDER BY sort_rank ASC
		LIMIT 1
	`, roomID, after.Rank))
}

// UpdateGapPrevBatch updates an existing gap chunk's backward pagination token.
func (tq *TimelineQuery) UpdateGapPrevBatch(ctx context.Context, gapID int64, prevBatch string) error {
	return tq.Exec(ctx, `UPDATE timeline_chunk SET prev_batch = $2 WHERE id = $1`, gapID, prevBatch)
}

// UpdateGapNextBatch updates an existing gap chunk's forward pagination token.
func (tq *TimelineQuery) UpdateGapNextBatch(ctx context.Context, gapID int64, nextBatch string) error {
	return tq.Exec(ctx, `UPDATE timeline_chunk SET next_batch = $2 WHERE id = $1`, gapID, nextBatch)
}

// DeleteChunk removes chunkID and stitches its prev_chunk and next_chunk together.
func (tq *TimelineQuery) DeleteChunk(ctx context.Context, chunkID int64) error {
	c, err := tq.GetChunk(ctx, chunkID)
	if err != nil || c == nil {
		return err
	}
	if err = tq.Exec(ctx, `DELETE FROM timeline_chunk WHERE id = $1`, chunkID); err != nil {
		return err
	}
	if c.PrevChunk.Valid {
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET next_chunk = $1 WHERE id = $2`, c.NextChunk, c.PrevChunk.Int64); err != nil {
			return err
		}
	}
	if c.NextChunk.Valid {
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET prev_chunk = $1 WHERE id = $2`, c.PrevChunk, c.NextChunk.Int64); err != nil {
			return err
		}
	}
	return nil
}

// EnsureLeadingGap records roomID's initial leading gap before its first items
// are stored. An empty prevBatch still creates a gap chunk so PaginateServer
// can fetch from "" when the server omitted prev_batch on the initial sync.
// Callers must only invoke this while roomID has no stored items yet, so a
// room that has already reached pagination complete never gains a new gap.
func (tq *TimelineQuery) EnsureLeadingGap(ctx context.Context, roomID id.RoomID, prevBatch string) error {
	if prevBatch == PrevBatchPaginationComplete {
		return nil
	}
	head, err := tq.GetHeadChunk(ctx, roomID)
	if err != nil {
		return err
	}
	if head == nil {
		_, err = tq.insertChunk(ctx, roomID, sql.NullInt64{}, sql.NullInt64{}, ChunkKindGap, prevBatch, -chunkRankStep)
		return err
	}
	if head.Kind == ChunkKindGap {
		if head.PrevBatch == "" && prevBatch != "" {
			return tq.UpdateGapPrevBatch(ctx, head.ID, prevBatch)
		}
		return nil
	}
	return nil
}

// SetLeadingGap sets or updates roomID's leading gap chunk, or removes it when
// prevBatch is PrevBatchPaginationComplete.
func (tq *TimelineQuery) SetLeadingGap(ctx context.Context, roomID id.RoomID, prevBatch string) error {
	head, err := tq.GetHeadChunk(ctx, roomID)
	if err != nil {
		return err
	}
	if prevBatch == PrevBatchPaginationComplete {
		if head != nil && head.Kind == ChunkKindGap {
			return tq.DeleteChunk(ctx, head.ID)
		}
		return nil
	}
	if head == nil {
		_, err = tq.insertChunk(ctx, roomID, sql.NullInt64{}, sql.NullInt64{}, ChunkKindGap, prevBatch, -chunkRankStep)
		return err
	}
	if head.Kind == ChunkKindGap {
		return tq.UpdateGapPrevBatch(ctx, head.ID, prevBatch)
	}
	_, err = tq.insertChunk(ctx, roomID, sql.NullInt64{}, sql.NullInt64{Int64: head.ID, Valid: true}, ChunkKindGap, prevBatch, head.SortRank-chunkRankStep)
	return err
}

// EnsureItemsAfterGap returns the items chunk immediately following gap, creating
// one if gap is at the tail or followed by another non-items chunk. When creating
// a midpoint chunk triggers a room rank rebalance, rankMap maps old chunk ranks
// to their reassigned values.
func (tq *TimelineQuery) EnsureItemsAfterGap(ctx context.Context, roomID id.RoomID, gap *TimelineChunk) (*TimelineChunk, map[int64]int64, error) {
	if gap.NextChunk.Valid {
		next, err := tq.GetChunk(ctx, gap.NextChunk.Int64)
		if err != nil {
			return nil, nil, err
		}
		if next != nil && next.Kind == ChunkKindItems {
			return next, nil, nil
		}
		if next != nil {
			var rankMap map[int64]int64
			if next.SortRank-gap.SortRank <= 1 {
				rankMap, err = tq.RebalanceRoomChunks(ctx, roomID)
				if err != nil {
					return nil, nil, err
				}
				gap, err = tq.GetChunk(ctx, gap.ID)
				if err != nil {
					return nil, nil, err
				}
				if gap == nil {
					return nil, nil, fmt.Errorf("timeline gap chunk missing after rebalance")
				}
				next, err = tq.GetChunk(ctx, next.ID)
				if err != nil {
					return nil, nil, err
				}
				if next == nil {
					return nil, nil, fmt.Errorf("timeline next chunk missing after rebalance")
				}
			}
			mid := gap.SortRank + (next.SortRank-gap.SortRank)/2
			chunk, err := tq.insertChunk(ctx, roomID, sql.NullInt64{Int64: gap.ID, Valid: true}, sql.NullInt64{Int64: next.ID, Valid: true}, ChunkKindItems, "", mid)
			return chunk, rankMap, err
		}
	}
	chunk, err := tq.insertChunk(ctx, roomID, sql.NullInt64{Int64: gap.ID, Valid: true}, sql.NullInt64{}, ChunkKindItems, "", gap.SortRank+chunkRankStep)
	return chunk, nil, err
}

// EnsureItemsBeforeGap returns the items chunk immediately preceding gap,
// creating one if gap is at the head or preceded by another non-items chunk.
// When creating a midpoint chunk triggers a room rank rebalance, rankMap maps
// old chunk ranks to their reassigned values.
func (tq *TimelineQuery) EnsureItemsBeforeGap(ctx context.Context, roomID id.RoomID, gap *TimelineChunk) (*TimelineChunk, map[int64]int64, error) {
	if gap.PrevChunk.Valid {
		prev, err := tq.GetChunk(ctx, gap.PrevChunk.Int64)
		if err != nil {
			return nil, nil, err
		}
		if prev != nil && prev.Kind == ChunkKindItems {
			return prev, nil, nil
		}
		if prev != nil {
			var rankMap map[int64]int64
			if gap.SortRank-prev.SortRank <= 1 {
				rankMap, err = tq.RebalanceRoomChunks(ctx, roomID)
				if err != nil {
					return nil, nil, err
				}
				gap, err = tq.GetChunk(ctx, gap.ID)
				if err != nil {
					return nil, nil, err
				}
				if gap == nil {
					return nil, nil, fmt.Errorf("timeline gap chunk missing after rebalance")
				}
				prev, err = tq.GetChunk(ctx, prev.ID)
				if err != nil {
					return nil, nil, err
				}
				if prev == nil {
					return nil, nil, fmt.Errorf("timeline prev chunk missing after rebalance")
				}
			}
			mid := prev.SortRank + (gap.SortRank-prev.SortRank)/2
			chunk, err := tq.insertChunk(ctx, roomID, sql.NullInt64{Int64: prev.ID, Valid: true}, sql.NullInt64{Int64: gap.ID, Valid: true}, ChunkKindItems, "", mid)
			return chunk, rankMap, err
		}
	}
	chunk, err := tq.insertChunk(ctx, roomID, sql.NullInt64{}, sql.NullInt64{Int64: gap.ID, Valid: true}, ChunkKindItems, "", gap.SortRank-chunkRankStep)
	return chunk, nil, err
}

// RebalanceRoomChunks reassigns evenly spaced sort_rank values to every chunk
// of roomID in linked-list order without touching timeline_item rows. It
// returns a map of changed oldRank -> newRank values.
func (tq *TimelineQuery) RebalanceRoomChunks(ctx context.Context, roomID id.RoomID) (map[int64]int64, error) {
	rows, err := tq.GetDB().Query(ctx, `SELECT id, sort_rank FROM timeline_chunk WHERE room_id = $1 ORDER BY sort_rank ASC`, roomID)
	if err != nil {
		return nil, err
	}
	type chunkRank struct {
		id   int64
		rank int64
	}
	var chunks []chunkRank
	var minRank int64
	for rows.Next() {
		var item chunkRank
		if err = rows.Scan(&item.id, &item.rank); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if len(chunks) == 0 || item.rank < minRank {
			minRank = item.rank
		}
		chunks = append(chunks, item)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil || len(chunks) == 0 {
		return nil, err
	}
	// Two-phase update avoids transient UNIQUE (room_id, sort_rank) collisions.
	tempBase := minRank - int64(len(chunks)) - 1
	for i, item := range chunks {
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET sort_rank = $1 WHERE id = $2`, tempBase-int64(i), item.id); err != nil {
			return nil, err
		}
	}
	rankMap := make(map[int64]int64, len(chunks))
	for i, item := range chunks {
		newRank := int64(i) * chunkRankStep
		if err = tq.Exec(ctx, `UPDATE timeline_chunk SET sort_rank = $1 WHERE id = $2`, newRank, item.id); err != nil {
			return nil, err
		}
		if item.rank != newRank {
			rankMap[item.rank] = newRank
		}
	}
	if len(rankMap) == 0 {
		return nil, nil
	}
	return rankMap, nil
}

// CleanupTimelineChunksAfterPrune drops emptied items chunks, collapses
// adjacent gaps, and marks roomID's leading gap as PrevBatchPruned.
func CleanupTimelineChunksAfterPrune(ctx context.Context, db SQLTxQueryExecer, roomID id.RoomID) error {
	type chunkRow struct {
		id       int64
		kind     int
		sortRank int64
		hasItems bool
	}
	rows, err := db.QueryContext(ctx, `
		SELECT c.id, c.kind, c.sort_rank,
		       EXISTS(SELECT 1 FROM timeline_item ti WHERE ti.chunk_id = c.id)
		FROM timeline_chunk c
		WHERE c.room_id = ?1
		ORDER BY c.sort_rank ASC
	`, roomID)
	if err != nil {
		return err
	}
	var chunks []chunkRow
	for rows.Next() {
		var c chunkRow
		var hasItems int
		if err = rows.Scan(&c.id, &c.kind, &c.sortRank, &hasItems); err != nil {
			_ = rows.Close()
			return err
		}
		c.hasItems = hasItems != 0
		chunks = append(chunks, c)
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if err = rows.Err(); err != nil {
		return err
	}
	// Drop empty items chunks and collapse consecutive gaps (keeping the newer one).
	var kept []chunkRow
	var toDelete []int64
	for _, c := range chunks {
		if c.kind == ChunkKindItems && !c.hasItems {
			toDelete = append(toDelete, c.id)
			continue
		}
		if c.kind == ChunkKindGap && len(kept) > 0 && kept[len(kept)-1].kind == ChunkKindGap {
			toDelete = append(toDelete, kept[len(kept)-1].id)
			kept[len(kept)-1] = c
			continue
		}
		kept = append(kept, c)
	}
	for _, cid := range toDelete {
		if _, err = db.ExecContext(ctx, `DELETE FROM timeline_chunk WHERE id = ?1`, cid); err != nil {
			return err
		}
	}
	// Rewire surviving chunks cleanly in rank order.
	for i, c := range kept {
		var prev, next sql.NullInt64
		if i > 0 {
			prev = sql.NullInt64{Int64: kept[i-1].id, Valid: true}
		}
		if i+1 < len(kept) {
			next = sql.NullInt64{Int64: kept[i+1].id, Valid: true}
		}
		if _, err = db.ExecContext(ctx, `UPDATE timeline_chunk SET prev_chunk = ?1, next_chunk = ?2 WHERE id = ?3`, prev, next, c.id); err != nil {
			return err
		}
	}
	if len(kept) == 0 {
		return nil
	}
	head := kept[0]
	if head.kind == ChunkKindGap {
		_, err = db.ExecContext(ctx, `UPDATE timeline_chunk SET prev_batch = ?1 WHERE id = ?2`, PrevBatchPruned, head.id)
		return err
	}
	var gapID int64
	if err = db.QueryRowContext(ctx, `
		INSERT INTO timeline_chunk (room_id, next_chunk, kind, prev_batch, sort_rank)
		VALUES (?1, ?2, 1, ?3, ?4)
		RETURNING id
	`, roomID, head.id, PrevBatchPruned, head.sortRank-chunkRankStep).Scan(&gapID); err != nil {
		return fmt.Errorf("insert pruned leading gap: %w", err)
	}
	_, err = db.ExecContext(ctx, `UPDATE timeline_chunk SET prev_chunk = ?1 WHERE id = ?2`, gapID, head.id)
	return err
}
