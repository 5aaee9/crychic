// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"context"
	"database/sql"
	"errors"

	"maunium.net/go/mautrix/id"
)

const (
	getTimelinePosQuery = `
		SELECT c.sort_rank, ti.seq
		FROM event e
		JOIN timeline_item ti ON ti.event_rowid = e.rowid AND ti.room_id = e.room_id
		JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE e.room_id = $1 AND e.event_id = $2
		LIMIT 1
	`
	getTimelineFromQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank >= $2 AND (c.sort_rank, ti.seq) >= ($2, $3)
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT $4
	`
	getTimelineFromBeforeGapQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank >= $2 AND c.sort_rank < $3 AND (c.sort_rank, ti.seq) >= ($2, $4)
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT $5
	`
	getTimelineTailQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT $2
	`
	getTimelineTailAfterGapQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank > $2
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT $3
	`
	getTimelineBeforeQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank <= $2 AND (c.sort_rank, ti.seq) < ($2, $3)
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT $4
	`
	getTimelineBeforeAfterGapQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank > $2 AND c.sort_rank <= $3 AND (c.sort_rank, ti.seq) < ($3, $4)
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT $5
	`
	getTimelineAfterQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank >= $2 AND (c.sort_rank, ti.seq) > ($2, $3)
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT $4
	`
	getTimelineAfterBeforeGapQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank >= $2 AND c.sort_rank < $3 AND (c.sort_rank, ti.seq) > ($2, $4)
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT $5
	`
	getTimelineRangeQuery = `
		SELECT ` + timelineEventColumns + `
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0
		  AND c.sort_rank >= $2 AND c.sort_rank <= $4
		  AND (c.sort_rank, ti.seq) > ($2, $3)
		  AND (c.sort_rank, ti.seq) < ($4, $5)
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT $6
	`
)

// Get returns up to limit events strictly before before (or from the newest
// contiguous segment when before is zero), stopping before any gap chunk.
func (tq *TimelineQuery) Get(ctx context.Context, roomID id.RoomID, limit int, before TimelinePos) ([]*Event, error) {
	var floorGap sql.NullInt64
	var err error
	if before.IsZero() {
		err = tq.GetDB().QueryRow(ctx, `SELECT MAX(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1`, roomID).Scan(&floorGap)
	} else {
		err = tq.GetDB().QueryRow(ctx, `SELECT MAX(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1 AND sort_rank < $2`, roomID, before.Rank).Scan(&floorGap)
	}
	if err != nil {
		return nil, err
	}
	switch {
	case before.IsZero() && !floorGap.Valid:
		return tq.QueryMany(ctx, getTimelineTailQuery, roomID, limit)
	case before.IsZero():
		return tq.QueryMany(ctx, getTimelineTailAfterGapQuery, roomID, floorGap.Int64, limit)
	case !floorGap.Valid:
		return tq.QueryMany(ctx, getTimelineBeforeQuery, roomID, before.Rank, before.Seq, limit)
	default:
		return tq.QueryMany(ctx, getTimelineBeforeAfterGapQuery, roomID, floorGap.Int64, before.Rank, before.Seq, limit)
	}
}

// GetPos returns the TimelinePos of eventID in roomID, or zero if absent.
func (tq *TimelineQuery) GetPos(ctx context.Context, roomID id.RoomID, eventID id.EventID) (TimelinePos, error) {
	var pos TimelinePos
	err := tq.GetDB().QueryRow(ctx, getTimelinePosQuery, roomID, eventID).Scan(&pos.Rank, &pos.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return TimelinePos{}, nil
	}
	return pos, err
}

// GetFrom returns up to limit events in roomID at or after from, ordered
// oldest-first, stopping before any gap chunk.
func (tq *TimelineQuery) GetFrom(ctx context.Context, roomID id.RoomID, from TimelinePos, limit int) ([]*Event, error) {
	if limit <= 0 || from.IsZero() {
		return nil, nil
	}
	var ceilGap sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MIN(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1 AND sort_rank > $2`, roomID, from.Rank).Scan(&ceilGap); err != nil {
		return nil, err
	}
	if !ceilGap.Valid {
		return tq.QueryMany(ctx, getTimelineFromQuery, roomID, from.Rank, from.Seq, limit)
	}
	return tq.QueryMany(ctx, getTimelineFromBeforeGapQuery, roomID, from.Rank, ceilGap.Int64, from.Seq, limit)
}

// GetAfter returns up to limit persisted events strictly after after, ordered
// oldest first, stopping before any gap chunk.
func (tq *TimelineQuery) GetAfter(ctx context.Context, roomID id.RoomID, limit int, after TimelinePos) ([]*Event, error) {
	if limit <= 0 || after.IsZero() {
		return nil, nil
	}
	var ceilGap sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MIN(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1 AND sort_rank > $2`, roomID, after.Rank).Scan(&ceilGap); err != nil {
		return nil, err
	}
	if !ceilGap.Valid {
		return tq.QueryMany(ctx, getTimelineAfterQuery, roomID, after.Rank, after.Seq, limit)
	}
	return tq.QueryMany(ctx, getTimelineAfterBeforeGapQuery, roomID, after.Rank, ceilGap.Int64, after.Seq, limit)
}

// GetRange returns up to limit persisted timeline events strictly between after
// and before, ordered oldest first.
func (tq *TimelineQuery) GetRange(ctx context.Context, roomID id.RoomID, after, before TimelinePos, limit int) ([]*Event, error) {
	if limit <= 0 || after.IsZero() || before.IsZero() || !after.Before(before) {
		return nil, nil
	}
	return tq.QueryMany(ctx, getTimelineRangeQuery, roomID, after.Rank, after.Seq, before.Rank, before.Seq, limit)
}
