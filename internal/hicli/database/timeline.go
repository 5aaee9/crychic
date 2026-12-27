// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"sync"

	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"
)

const (
	ChunkKindItems = 0
	ChunkKindGap   = 1

	chunkRankStep int64 = 1 << 20
)

// TimelinePos identifies a persisted event's position in a room's timeline.
// Rank orders chunks within a room and Seq orders items within a chunk.
// Persisted items never have Seq == 0, so a zero Seq marks a detached or
// local-only event.
type TimelinePos struct {
	Rank int64 `json:"rank"`
	Seq  int64 `json:"seq"`
}

func (p TimelinePos) IsZero() bool { return p.Seq == 0 }

func (p TimelinePos) Compare(other TimelinePos) int {
	return cmp.Or(cmp.Compare(p.Rank, other.Rank), cmp.Compare(p.Seq, other.Seq))
}

func (p TimelinePos) Before(other TimelinePos) bool { return p.Compare(other) < 0 }
func (p TimelinePos) After(other TimelinePos) bool  { return p.Compare(other) > 0 }

// RemapTimelinePos updates pos.Rank according to rankMap when pos is non-zero.
func RemapTimelinePos(pos TimelinePos, rankMap map[int64]int64) TimelinePos {
	if pos.IsZero() || len(rankMap) == 0 {
		return pos
	}
	if nextRank, ok := rankMap[pos.Rank]; ok {
		pos.Rank = nextRank
	}
	return pos
}

// ComposeRankMaps folds a sequential rank remap next onto base so callers can
// translate positions captured before multiple rebalances in one lookup.
func ComposeRankMaps(base, next map[int64]int64) map[int64]int64 {
	if len(next) == 0 {
		return base
	}
	if len(base) == 0 {
		out := make(map[int64]int64, len(next))
		for k, v := range next {
			out[k] = v
		}
		return out
	}
	out := make(map[int64]int64, len(base)+len(next))
	for oldRank, midRank := range base {
		if finalRank, ok := next[midRank]; ok {
			if finalRank != oldRank {
				out[oldRank] = finalRank
			}
		} else {
			out[oldRank] = midRank
		}
	}
	for k, v := range next {
		if _, exists := base[k]; !exists && k != v {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// A TimelineRowTuple combines a timeline position with an event row ID.
// It is used in the `timeline` field of sync payloads.
type TimelineRowTuple struct {
	Timeline TimelinePos `json:"timeline_pos"`
	Event    EventRowID  `json:"event_rowid"`
}

// TimelineChunk is one node of a room's linked timeline: either an items chunk
// (kind == ChunkKindItems) or a gap chunk (kind == ChunkKindGap).
type TimelineChunk struct {
	ID        int64
	RoomID    id.RoomID
	PrevChunk sql.NullInt64
	NextChunk sql.NullInt64
	Kind      int
	PrevBatch string
	NextBatch string
	SortRank  int64
}

// TimelineQuery operates on timeline_chunk and timeline_item.
type TimelineQuery struct {
	*dbutil.QueryHelper[*Event]

	mu sync.Mutex
}

// SQLTxQueryExecer matches both *sql.Tx and dbutil.Database for shared cleanup.
type SQLTxQueryExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const timelineEventColumns = `
	event.rowid, c.sort_rank, ti.seq,
	event.room_id, event.event_id, event.sender, event.type, event.state_key, event.timestamp,
	event.content, event.decrypted, event.decrypted_type, event.unsigned, event.local_content,
	event.transaction_id, event.redacted_by, event.relates_to, event.relation_type,
	event.megolm_session_id, event.decryption_error, event.send_error, event.reactions,
	event.own_reactions, event.last_edit_rowid, event.unread_type, event.sticky_duration,
	event.unknown_top_level
`

const (
	clearTimelineChunksQuery   = `DELETE FROM timeline_chunk WHERE room_id = $1`
	checkTimelineContainsQuery = `SELECT EXISTS(SELECT 1 FROM timeline_item WHERE room_id = $1 AND event_rowid = $2)`
	getTimelineItemChunkQuery  = `
		SELECT ti.chunk_id, c.sort_rank, ti.seq
		FROM timeline_item ti
		JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE ti.room_id = $1 AND ti.event_rowid = $2
	`
	getEarliestTimelineEventIDQuery = `
		SELECT e.event_id
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND e.event_id LIKE '$%'
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT 1
	`
	getEarliestTimelineEventIDAfterQuery = `
		SELECT e.event_id
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank > $2 AND e.event_id LIKE '$%'
		ORDER BY c.sort_rank ASC, ti.seq ASC
		LIMIT 1
	`
	getLatestTimelineEventIDBeforeQuery = `
		SELECT e.event_id
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = $1 AND c.kind = 0 AND c.sort_rank < $2 AND e.event_id LIKE '$%'
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT 1
	`
)

// Clear removes all timeline chunks and items of roomID.
func (tq *TimelineQuery) Clear(ctx context.Context, roomID id.RoomID) error {
	return tq.Exec(ctx, clearTimelineChunksQuery, roomID)
}

func (tq *TimelineQuery) Has(ctx context.Context, roomID id.RoomID, eventRowID EventRowID) (exists bool, err error) {
	err = tq.GetDB().QueryRow(ctx, checkTimelineContainsQuery, roomID, eventRowID).Scan(&exists)
	return
}

// GetItemPosition returns the chunk ID and TimelinePos of eventRowID in roomID,
// or found=false when it is not in the room's timeline.
func (tq *TimelineQuery) GetItemPosition(ctx context.Context, roomID id.RoomID, eventRowID EventRowID) (chunkID int64, pos TimelinePos, found bool, err error) {
	err = tq.GetDB().QueryRow(ctx, getTimelineItemChunkQuery, roomID, eventRowID).Scan(&chunkID, &pos.Rank, &pos.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, TimelinePos{}, false, nil
	}
	if err != nil {
		return 0, TimelinePos{}, false, err
	}
	return chunkID, pos, true, nil
}

// HasInLiveSegment reports whether eventRowID is stored in roomID's latest
// contiguous segment (after the newest gap chunk, if any).
func (tq *TimelineQuery) HasInLiveSegment(ctx context.Context, roomID id.RoomID, eventRowID EventRowID) (bool, error) {
	var floorGap sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MAX(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1`, roomID).Scan(&floorGap); err != nil {
		return false, err
	}
	_, pos, found, err := tq.GetItemPosition(ctx, roomID, eventRowID)
	if err != nil || !found {
		return false, err
	}
	if floorGap.Valid && pos.Rank <= floorGap.Int64 {
		return false, nil
	}
	return true, nil
}

// GetEarliestEventID returns the oldest server-assigned event ID in roomID's timeline.
func (tq *TimelineQuery) GetEarliestEventID(ctx context.Context, roomID id.RoomID) (id.EventID, error) {
	var eventID id.EventID
	err := tq.GetDB().QueryRow(ctx, getEarliestTimelineEventIDQuery, roomID).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return eventID, err
}

// GetEarliestEventIDAfter returns the oldest server-assigned event ID in roomID
// strictly after rank (used for live-segment checks and PrevBatchPruned recovery).
func (tq *TimelineQuery) GetEarliestEventIDAfter(ctx context.Context, roomID id.RoomID, afterRank int64) (id.EventID, error) {
	var eventID id.EventID
	err := tq.GetDB().QueryRow(ctx, getEarliestTimelineEventIDAfterQuery, roomID, afterRank).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return eventID, err
}

// GetLatestEventIDBefore returns the newest server-assigned event ID in roomID
// strictly before beforeRank (used to bootstrap forward pagination across a gap).
func (tq *TimelineQuery) GetLatestEventIDBefore(ctx context.Context, roomID id.RoomID, beforeRank int64) (id.EventID, error) {
	var eventID id.EventID
	err := tq.GetDB().QueryRow(ctx, getLatestTimelineEventIDBeforeQuery, roomID, beforeRank).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return eventID, err
}

// GetEarliestInLiveSegment returns the oldest server-assigned event ID in
// roomID's latest contiguous segment (after the newest gap chunk, if any).
func (tq *TimelineQuery) GetEarliestInLiveSegment(ctx context.Context, roomID id.RoomID) (id.EventID, error) {
	var floorGap sql.NullInt64
	if err := tq.GetDB().QueryRow(ctx, `SELECT MAX(sort_rank) FROM timeline_chunk WHERE room_id = $1 AND kind = 1`, roomID).Scan(&floorGap); err != nil {
		return "", err
	}
	if !floorGap.Valid {
		return tq.GetEarliestEventID(ctx, roomID)
	}
	return tq.GetEarliestEventIDAfter(ctx, roomID, floorGap.Int64)
}
