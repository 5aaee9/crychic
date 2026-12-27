// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"context"
	"database/sql"
	"errors"

	"maunium.net/go/mautrix/id"
)

const insertTimelineItemQuery = `
	INSERT INTO timeline_item (room_id, chunk_id, seq, event_rowid)
	VALUES ($1, $2, $3, $4)
	ON CONFLICT (event_rowid) DO NOTHING
	RETURNING seq, event_rowid
`

// AppendToChunk adds rowIDs (oldest first) to the end of chunk.
func (tq *TimelineQuery) AppendToChunk(ctx context.Context, roomID id.RoomID, chunk *TimelineChunk, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	return tq.appendToChunk(ctx, roomID, chunk, rowIDs)
}

func (tq *TimelineQuery) appendToChunk(ctx context.Context, roomID id.RoomID, chunk *TimelineChunk, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	if len(rowIDs) == 0 {
		return make([]TimelineRowTuple, 0), nil
	}
	tq.mu.Lock()
	defer tq.mu.Unlock()
	var maxSeq sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MAX(seq) FROM timeline_item WHERE chunk_id = $1`, chunk.ID).Scan(&maxSeq); err != nil {
		return nil, err
	}
	nextSeq := int64(1)
	if maxSeq.Valid && maxSeq.Int64 >= 1 {
		nextSeq = maxSeq.Int64 + 1
	}
	tuples := make([]TimelineRowTuple, 0, len(rowIDs))
	for _, rowID := range rowIDs {
		var seq int64
		var insertedRow EventRowID
		err := tq.GetDB().QueryRow(ctx, insertTimelineItemQuery, roomID, chunk.ID, nextSeq, rowID).Scan(&seq, &insertedRow)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		nextSeq++
		tuples = append(tuples, TimelineRowTuple{
			Timeline: TimelinePos{Rank: chunk.SortRank, Seq: seq},
			Event:    insertedRow,
		})
	}
	return tuples, nil
}

// Append adds rowIDs to the end of roomID's tail items chunk, creating one if needed.
func (tq *TimelineQuery) Append(ctx context.Context, roomID id.RoomID, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	if len(rowIDs) == 0 {
		return make([]TimelineRowTuple, 0), nil
	}
	tail, err := tq.GetTailChunk(ctx, roomID)
	if err != nil {
		return nil, err
	}
	var chunk *TimelineChunk
	switch {
	case tail == nil:
		chunk, err = tq.insertChunk(ctx, roomID, sql.NullInt64{}, sql.NullInt64{}, ChunkKindItems, "", 0)
	case tail.Kind == ChunkKindItems:
		chunk = tail
	default:
		chunk, err = tq.insertChunk(ctx, roomID, sql.NullInt64{Int64: tail.ID, Valid: true}, sql.NullInt64{}, ChunkKindItems, "", tail.SortRank+chunkRankStep)
	}
	if err != nil {
		return nil, err
	}
	return tq.appendToChunk(ctx, roomID, chunk, rowIDs)
}

// AppendWithGap records a true sync gap before appending rowIDs in a new tail
// items chunk, preserving every older chunk in roomID.
func (tq *TimelineQuery) AppendWithGap(ctx context.Context, roomID id.RoomID, prevBatch string, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	hasItems, err := tq.HasAnyItems(ctx, roomID)
	if err != nil {
		return nil, err
	}
	if !hasItems {
		if err = tq.SetLeadingGap(ctx, roomID, prevBatch); err != nil {
			return nil, err
		}
		return tq.Append(ctx, roomID, rowIDs)
	}
	tail, err := tq.GetTailChunk(ctx, roomID)
	if err != nil {
		return nil, err
	}
	if prevBatch != PrevBatchPaginationComplete {
		if tail != nil && tail.Kind == ChunkKindGap {
			if err = tq.UpdateGapPrevBatch(ctx, tail.ID, prevBatch); err != nil {
				return nil, err
			}
		} else {
			prev := sql.NullInt64{}
			rank := int64(0)
			if tail != nil {
				prev = sql.NullInt64{Int64: tail.ID, Valid: true}
				rank = tail.SortRank + chunkRankStep
			}
			tail, err = tq.insertChunk(ctx, roomID, prev, sql.NullInt64{}, ChunkKindGap, prevBatch, rank)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(rowIDs) == 0 {
		return make([]TimelineRowTuple, 0), nil
	}
	prev := sql.NullInt64{}
	rank := int64(0)
	if tail != nil {
		prev = sql.NullInt64{Int64: tail.ID, Valid: true}
		rank = tail.SortRank + chunkRankStep
	}
	chunk, err := tq.insertChunk(ctx, roomID, prev, sql.NullInt64{}, ChunkKindItems, "", rank)
	if err != nil {
		return nil, err
	}
	return tq.appendToChunk(ctx, roomID, chunk, rowIDs)
}

// ReplaceLiveSegment replaces only the contiguous items chunks after roomID's
// newest gap chunk (leaving older chunks untouched), updates or inserts that
// preceding gap's prevBatch, and appends rowIDs into a fresh tail items chunk.
func (tq *TimelineQuery) ReplaceLiveSegment(ctx context.Context, roomID id.RoomID, prevBatch string, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	gap, err := tq.GetGapBefore(ctx, roomID, TimelinePos{})
	if err != nil {
		return nil, err
	}
	if gap == nil {
		if err = tq.Clear(ctx, roomID); err != nil {
			return nil, err
		}
		if err = tq.SetLeadingGap(ctx, roomID, prevBatch); err != nil {
			return nil, err
		}
		return tq.Append(ctx, roomID, rowIDs)
	}
	if err = tq.Exec(ctx, `DELETE FROM timeline_chunk WHERE room_id = $1 AND sort_rank > $2`, roomID, gap.SortRank); err != nil {
		return nil, err
	}
	if err = tq.Exec(ctx, `UPDATE timeline_chunk SET next_chunk = NULL WHERE id = $1`, gap.ID); err != nil {
		return nil, err
	}
	if prevBatch == PrevBatchPaginationComplete {
		if err = tq.DeleteChunk(ctx, gap.ID); err != nil {
			return nil, err
		}
	} else if prevBatch != "" {
		if err = tq.UpdateGapPrevBatch(ctx, gap.ID, prevBatch); err != nil {
			return nil, err
		}
	}
	return tq.Append(ctx, roomID, rowIDs)
}

// PrependToChunk adds rowIDs (sorted newest first) to the start of chunk.
func (tq *TimelineQuery) PrependToChunk(ctx context.Context, roomID id.RoomID, chunk *TimelineChunk, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	if len(rowIDs) == 0 {
		return make([]TimelineRowTuple, 0), nil
	}
	tq.mu.Lock()
	defer tq.mu.Unlock()
	var minSeq sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MIN(seq) FROM timeline_item WHERE chunk_id = $1`, chunk.ID).Scan(&minSeq); err != nil {
		return nil, err
	}
	nextSeq := int64(-2)
	if minSeq.Valid && minSeq.Int64 < 0 {
		nextSeq = minSeq.Int64 - 1
	}
	tuples := make([]TimelineRowTuple, 0, len(rowIDs))
	for _, rowID := range rowIDs {
		var seq int64
		var insertedRow EventRowID
		err := tq.GetDB().QueryRow(ctx, insertTimelineItemQuery, roomID, chunk.ID, nextSeq, rowID).Scan(&seq, &insertedRow)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		nextSeq--
		tuples = append(tuples, TimelineRowTuple{
			Timeline: TimelinePos{Rank: chunk.SortRank, Seq: seq},
			Event:    insertedRow,
		})
	}
	return tuples, nil
}

// Prepend adds rowIDs (sorted newest first) to the start of roomID's oldest
// items chunk, creating one if roomID has none.
func (tq *TimelineQuery) Prepend(ctx context.Context, roomID id.RoomID, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	if len(rowIDs) == 0 {
		return make([]TimelineRowTuple, 0), nil
	}
	chunk, err := scanTimelineChunk(tq.GetDB().QueryRow(ctx, `
		SELECT id, room_id, prev_chunk, next_chunk, kind, prev_batch, next_batch, sort_rank
		FROM timeline_chunk
		WHERE room_id = $1 AND kind = 0
		ORDER BY sort_rank ASC
		LIMIT 1
	`, roomID))
	if err != nil {
		return nil, err
	}
	if chunk == nil {
		tail, err := tq.GetTailChunk(ctx, roomID)
		if err != nil {
			return nil, err
		}
		prev := sql.NullInt64{}
		rank := int64(0)
		if tail != nil {
			prev = sql.NullInt64{Int64: tail.ID, Valid: true}
			rank = tail.SortRank + chunkRankStep
		}
		chunk, err = tq.insertChunk(ctx, roomID, prev, sql.NullInt64{}, ChunkKindItems, "", rank)
		if err != nil {
			return nil, err
		}
	}
	return tq.PrependToChunk(ctx, roomID, chunk, rowIDs)
}
