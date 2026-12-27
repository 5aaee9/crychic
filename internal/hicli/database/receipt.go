// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package database

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	upsertReceiptQuery = `
		INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (room_id, user_id, receipt_type, thread_id) DO UPDATE
			SET event_id = excluded.event_id,
			    timestamp = excluded.timestamp
	`
	getReadReceiptsQuery = `
		SELECT rc.room_id, rc.user_id, rc.receipt_type, rc.thread_id, rc.event_id, rc.timestamp,
		       COALESCE(c.sort_rank, 0), COALESCE(ti.seq, 0)
		FROM receipt rc
		LEFT JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		LEFT JOIN timeline_item ti ON ti.event_rowid = e.rowid
		LEFT JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE rc.room_id = ?1
		  AND rc.receipt_type = 'm.read'
		  AND rc.event_id IN ($2)
		  AND (rc.thread_id = 'main' OR (rc.thread_id = '' AND COALESCE(e.relation_type, '') <> 'm.thread'))
	`
	getMainReadReceiptsInRangeQuery = `
		SELECT rc.room_id, rc.user_id, rc.receipt_type, rc.thread_id, rc.event_id, rc.timestamp,
		       c.sort_rank, ti.seq
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		JOIN receipt rc ON rc.room_id = e.room_id AND rc.event_id = e.event_id
		WHERE c.room_id = ?1
		  AND c.kind = 0
		  AND (c.sort_rank > ?2 OR (c.sort_rank = ?2 AND ti.seq >= ?3))
		  AND (c.sort_rank < ?4 OR (c.sort_rank = ?4 AND ti.seq <= ?5))
		  AND rc.receipt_type = 'm.read'
		  AND (rc.thread_id = 'main' OR (rc.thread_id = '' AND COALESCE(e.relation_type, '') <> 'm.thread'))
		ORDER BY c.sort_rank DESC, ti.seq DESC, rc.timestamp DESC
	`
	getMainReadReceiptsFromPosQuery = `
		SELECT rc.room_id, rc.user_id, rc.receipt_type, rc.thread_id, rc.event_id, rc.timestamp,
		       c.sort_rank, ti.seq
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		JOIN receipt rc ON rc.room_id = e.room_id AND rc.event_id = e.event_id
		WHERE c.room_id = ?1
		  AND c.kind = 0
		  AND (c.sort_rank > ?2 OR (c.sort_rank = ?2 AND ti.seq >= ?3))
		  AND rc.receipt_type = 'm.read'
		  AND (rc.thread_id = 'main' OR (rc.thread_id = '' AND COALESCE(e.relation_type, '') <> 'm.thread'))
		ORDER BY c.sort_rank DESC, ti.seq DESC, rc.timestamp DESC
	`
	lookupReceiptTargetsQuery = `
		SELECT e.event_id, COALESCE(e.relation_type, ''), COALESCE(e.relates_to, ''),
		       COALESCE(c.sort_rank, 0), COALESCE(ti.seq, 0)
		FROM event e
		LEFT JOIN timeline_item ti ON ti.event_rowid = e.rowid
		LEFT JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE e.room_id = ?1 AND e.event_id IN ($2)
	`
)

var receiptMassInserter = dbutil.NewMassInsertBuilder[*Receipt, [1]any](upsertReceiptQuery, "($1, $%d, $%d, $%d, $%d, $%d)")

type ReceiptQuery struct {
	*dbutil.QueryHelper[*Receipt]
}

func (rq *ReceiptQuery) Put(ctx context.Context, receipt *Receipt) error {
	return rq.Exec(ctx, upsertReceiptQuery, receipt.sqlVariables()...)
}

func (rq *ReceiptQuery) PutMany(ctx context.Context, roomID id.RoomID, receipts ...*Receipt) error {
	if len(receipts) > 1000 {
		return rq.GetDB().DoTxn(ctx, nil, func(ctx context.Context) error {
			for receiptChunk := range slices.Chunk(receipts, 200) {
				err := rq.PutMany(ctx, roomID, receiptChunk...)
				if err != nil {
					return err
				}
			}
			return nil
		})
	}
	query, params := receiptMassInserter.Build([1]any{roomID}, receipts)
	return rq.Exec(ctx, query, params...)
}

// ReceiptEventTarget holds the timeline position and thread relation of an
// event referenced by a receipt.
type ReceiptEventTarget struct {
	RelationType event.RelationType
	RelatesTo    id.EventID
	TimelinePos  TimelinePos
}

func scanReceiptWithPos(row dbutil.Scannable) (*Receipt, error) {
	var r Receipt
	var ts int64
	if err := row.Scan(
		&r.RoomID, &r.UserID, &r.ReceiptType, &r.ThreadID, &r.EventID, &ts,
		&r.TimelinePos.Rank, &r.TimelinePos.Seq,
	); err != nil {
		return nil, err
	}
	r.Timestamp = jsontime.UM(time.UnixMilli(ts))
	return &r, nil
}

func (rq *ReceiptQuery) GetManyRead(ctx context.Context, roomID id.RoomID, eventIDs []id.EventID) (map[id.EventID][]*Receipt, error) {
	output := make(map[id.EventID][]*Receipt)
	if len(eventIDs) == 0 {
		return output, nil
	}
	for chunk := range slices.Chunk(eventIDs, 500) {
		args := make([]any, len(chunk)+1)
		placeholders := make([]string, len(chunk))
		args[0] = roomID
		for i, evtID := range chunk {
			args[i+1] = evtID
			placeholders[i] = fmt.Sprintf("?%d", i+2)
		}
		query := strings.Replace(getReadReceiptsQuery, "$2", strings.Join(placeholders, ", "), 1)
		rows, err := rq.GetDB().Query(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			receipt, err := scanReceiptWithPos(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			output[receipt.EventID] = append(output[receipt.EventID], receipt)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return output, nil
}

// GetMainReadInRange returns main-timeline m.read receipts whose target event
// sits at or after minPos (and at or before maxPos unless includeTail is true),
// ordered from newest to oldest TimelinePos.
func (rq *ReceiptQuery) GetMainReadInRange(ctx context.Context, roomID id.RoomID, minPos, maxPos TimelinePos, includeTail bool) ([]*Receipt, error) {
	if minPos.IsZero() {
		return nil, nil
	}
	var (
		query string
		args  []any
	)
	if includeTail || maxPos.IsZero() {
		query = getMainReadReceiptsFromPosQuery
		args = []any{roomID, minPos.Rank, minPos.Seq}
	} else {
		query = getMainReadReceiptsInRangeQuery
		args = []any{roomID, minPos.Rank, minPos.Seq, maxPos.Rank, maxPos.Seq}
	}
	rows, err := rq.GetDB().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var output []*Receipt
	for rows.Next() {
		receipt, err := scanReceiptWithPos(rows)
		if err != nil {
			return nil, err
		}
		output = append(output, receipt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return output, nil
}

// LookupEventTargets resolves timeline positions and thread relations for the
// given event IDs in roomID.
func (rq *ReceiptQuery) LookupEventTargets(ctx context.Context, roomID id.RoomID, eventIDs []id.EventID) (map[id.EventID]ReceiptEventTarget, error) {
	output := make(map[id.EventID]ReceiptEventTarget, len(eventIDs))
	if len(eventIDs) == 0 {
		return output, nil
	}
	for chunk := range slices.Chunk(eventIDs, 500) {
		args := make([]any, len(chunk)+1)
		placeholders := make([]string, len(chunk))
		args[0] = roomID
		for i, evtID := range chunk {
			args[i+1] = evtID
			placeholders[i] = fmt.Sprintf("?%d", i+2)
		}
		query := strings.Replace(lookupReceiptTargetsQuery, "$2", strings.Join(placeholders, ", "), 1)
		rows, err := rq.GetDB().Query(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var evtID id.EventID
			var relType string
			var relatesTo string
			var pos TimelinePos
			if err := rows.Scan(&evtID, &relType, &relatesTo, &pos.Rank, &pos.Seq); err != nil {
				_ = rows.Close()
				return nil, err
			}
			output[evtID] = ReceiptEventTarget{
				RelationType: event.RelationType(relType),
				RelatesTo:    id.EventID(relatesTo),
				TimelinePos:  pos,
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return output, nil
}

type Receipt struct {
	RoomID      id.RoomID          `json:"room_id,omitempty"`
	UserID      id.UserID          `json:"user_id"`
	ReceiptType event.ReceiptType  `json:"receipt_type"`
	ThreadID    event.ThreadID     `json:"thread_id,omitempty"`
	EventID     id.EventID         `json:"event_id"`
	Timestamp   jsontime.UnixMilli `json:"timestamp"`
	TimelinePos TimelinePos        `json:"timeline_pos,omitzero"`
}

func (r *Receipt) Scan(row dbutil.Scannable) (*Receipt, error) {
	var ts int64
	err := row.Scan(&r.RoomID, &r.UserID, &r.ReceiptType, &r.ThreadID, &r.EventID, &ts)
	if err != nil {
		return nil, err
	}
	r.Timestamp = jsontime.UM(time.UnixMilli(ts))
	return r, nil
}

func (r *Receipt) sqlVariables() []any {
	return []any{r.RoomID, r.UserID, r.ReceiptType, r.ThreadID, r.EventID, r.Timestamp.UnixMilli()}
}

func (r *Receipt) GetMassInsertValues() [5]any {
	return [5]any{r.UserID, r.ReceiptType, r.ThreadID, r.EventID, r.Timestamp.UnixMilli()}
}
