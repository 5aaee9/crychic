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
	"math"
	"sync"

	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"
)

const (
	clearTimelineQuery = `
		DELETE FROM timeline WHERE room_id = $1
	`
	appendTimelineQuery = `
		INSERT INTO timeline (room_id, event_rowid) VALUES ($1, $2)
		ON CONFLICT DO NOTHING
		RETURNING rowid, event_rowid
	`
	prependTimelineQuery = `
		INSERT INTO timeline (room_id, rowid, event_rowid) VALUES ($1, $2, $3)
	`
	checkTimelineContainsQuery = `
		SELECT EXISTS(SELECT 1 FROM timeline WHERE room_id = $1 AND event_rowid = $2)
	`
	getEarliestTimelineEventIDQuery = `
		SELECT event.event_id
		FROM timeline
		JOIN event ON event.rowid = timeline.event_rowid
		WHERE timeline.room_id = $1 AND event.event_id LIKE '$%'
		ORDER BY timeline.rowid ASC
		LIMIT 1
	`
	findMinRowIDQuery   = `SELECT COALESCE(MIN(rowid), 0) FROM timeline`
	getTimelinePosQuery = `
		SELECT timeline.rowid
		FROM timeline
		JOIN event ON event.rowid = timeline.event_rowid
		WHERE timeline.room_id = $1 AND event.event_id = $2
		LIMIT 1
	`
	getTimelineQuery = `
		SELECT event.rowid, 0, timeline.rowid,
		       event.room_id, event_id, sender, type, state_key, timestamp, content, decrypted, decrypted_type,
		       unsigned, local_content, transaction_id, redacted_by, relates_to, relation_type,
		       megolm_session_id, decryption_error, send_error, reactions, own_reactions, last_edit_rowid,
		       unread_type, sticky_duration, unknown_top_level
		FROM timeline
		JOIN event ON event.rowid = timeline.event_rowid
		WHERE timeline.room_id = $1 AND timeline.rowid < $2
		ORDER BY timeline.rowid DESC
		LIMIT $3
	`
	getTimelineFromQuery = `
		SELECT event.rowid, 0, timeline.rowid,
		       event.room_id, event_id, sender, type, state_key, timestamp, content, decrypted, decrypted_type,
		       unsigned, local_content, transaction_id, redacted_by, relates_to, relation_type,
		       megolm_session_id, decryption_error, send_error, reactions, own_reactions, last_edit_rowid,
		       unread_type, sticky_duration, unknown_top_level
		FROM timeline
		JOIN event ON event.rowid = timeline.event_rowid
		WHERE timeline.room_id = $1 AND timeline.rowid >= $2
		ORDER BY timeline.rowid ASC
		LIMIT $3
	`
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

// A TimelineRowTuple combines a timeline position with an event row ID.
// It is used in the `timeline` field of sync payloads.
type TimelineRowTuple struct {
	Timeline TimelinePos `json:"timeline_pos"`
	Event    EventRowID  `json:"event_rowid"`
}

var timelineRowTupleScanner = dbutil.ConvertRowFn[TimelineRowTuple](func(row dbutil.Scannable) (trt TimelineRowTuple, err error) {
	err = row.Scan(&trt.Timeline.Seq, &trt.Event)
	return
})

func (trt TimelineRowTuple) GetMassInsertValues() [2]any {
	return [2]any{trt.Timeline.Seq, trt.Event}
}

var appendTimelineQueryBuilder = dbutil.NewMassInsertBuilder[EventRowID, [1]any](appendTimelineQuery, "($1, $%d)")
var prependTimelineQueryBuilder = dbutil.NewMassInsertBuilder[TimelineRowTuple, [1]any](prependTimelineQuery, "($1, $%d, $%d)")

type TimelineQuery struct {
	*dbutil.QueryHelper[*Event]

	minRowID      int64
	minRowIDFound bool
	prependLock   sync.Mutex
}

// Clear clears the timeline of a given room.
func (tq *TimelineQuery) Clear(ctx context.Context, roomID id.RoomID) error {
	return tq.Exec(ctx, clearTimelineQuery, roomID)
}

func (tq *TimelineQuery) reserveRowIDs(ctx context.Context, count int) (startFrom int64, err error) {
	tq.prependLock.Lock()
	defer tq.prependLock.Unlock()
	if !tq.minRowIDFound {
		err = tq.GetDB().QueryRow(ctx, findMinRowIDQuery).Scan(&tq.minRowID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return
		}
		if tq.minRowID >= 0 {
			// No negative row IDs exist, start at -2
			tq.minRowID = -2
		} else {
			// We fetched the lowest row ID, but we want the next available one, so decrement one
			tq.minRowID--
		}
		tq.minRowIDFound = true
	}
	startFrom = tq.minRowID
	tq.minRowID -= int64(count)
	return
}

// Prepend adds the given event row IDs to the beginning of the timeline.
// The events must be sorted in reverse chronological order (newest event first).
func (tq *TimelineQuery) Prepend(ctx context.Context, roomID id.RoomID, rowIDs []EventRowID) (prependEntries []TimelineRowTuple, err error) {
	var startFrom int64
	startFrom, err = tq.reserveRowIDs(ctx, len(rowIDs))
	if err != nil {
		return
	}
	prependEntries = make([]TimelineRowTuple, len(rowIDs))
	for i, rowID := range rowIDs {
		prependEntries[i] = TimelineRowTuple{
			Timeline: TimelinePos{Seq: startFrom - int64(i)},
			Event:    rowID,
		}
	}
	query, params := prependTimelineQueryBuilder.Build([1]any{roomID}, prependEntries)
	err = tq.Exec(ctx, query, params...)
	return
}

// Append adds the given event row IDs to the end of the timeline.
func (tq *TimelineQuery) Append(ctx context.Context, roomID id.RoomID, rowIDs []EventRowID) ([]TimelineRowTuple, error) {
	query, params := appendTimelineQueryBuilder.Build([1]any{roomID}, rowIDs)
	return timelineRowTupleScanner.NewRowIter(tq.GetDB().Query(ctx, query, params...)).AsList()
}

func (tq *TimelineQuery) Get(ctx context.Context, roomID id.RoomID, limit int, before TimelinePos) ([]*Event, error) {
	beforeSeq := before.Seq
	if before.IsZero() {
		beforeSeq = math.MaxInt64
	}
	return tq.QueryMany(ctx, getTimelineQuery, roomID, beforeSeq, limit)
}

// GetPos returns the TimelinePos of eventID in roomID, or zero if absent.
func (tq *TimelineQuery) GetPos(ctx context.Context, roomID id.RoomID, eventID id.EventID) (TimelinePos, error) {
	var pos TimelinePos
	err := tq.GetDB().QueryRow(ctx, getTimelinePosQuery, roomID, eventID).Scan(&pos.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return TimelinePos{}, nil
	}
	return pos, err
}

// GetFrom returns up to limit events in roomID at or after from, ordered
// oldest-first.
func (tq *TimelineQuery) GetFrom(ctx context.Context, roomID id.RoomID, from TimelinePos, limit int) ([]*Event, error) {
	return tq.QueryMany(ctx, getTimelineFromQuery, roomID, from.Seq, limit)
}

func (tq *TimelineQuery) Has(ctx context.Context, roomID id.RoomID, eventRowID EventRowID) (exists bool, err error) {
	err = tq.GetDB().QueryRow(ctx, checkTimelineContainsQuery, roomID, eventRowID).Scan(&exists)
	return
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
