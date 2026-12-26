// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"strings"

	"crychic/internal/hicli/database"
	"github.com/liustack/sqlite/search"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// searchEventRowIDs returns the messages, at most limit, that hold every word
// of query, in roomIDs or, when empty, in any joined room: the newest first, or
// with SearchRelevance those that fit query best first, the newer of two that
// fit it alike first. When sender is non-empty, only messages from sender are
// returned (and an empty query lists their newest messages).
func searchEventRowIDs(ctx context.Context, db *sql.DB, query string, roomIDs []id.RoomID, sender id.UserID, order SearchOrder, limit, offset int) ([]database.EventRowID, error) {
	if offset < 0 {
		offset = 0
	}
	hasQuery := strings.TrimSpace(query) != ""
	if !hasQuery && sender == "" {
		return nil, nil
	}
	ranked := hasQuery && order == SearchRelevance
	var args []any
	q := `SELECT event.rowid FROM event`
	if ranked {
		// FTS5 gives the matches and their rank, each event is read by
		// rowid: the filters and the sort only see the messages found.
		q += ` JOIN event_search ON event_search.rowid = event.rowid`
	}
	q += ` WHERE redacted_by IS NULL AND unsigned ->> ? IS NULL`
	args = append(args, msc.SoftFailed.Unstable)
	if hasQuery {
		if ranked {
			q += ` AND event_search MATCH ?`
		} else {
			q += ` AND event.rowid IN (SELECT rowid FROM event_search WHERE event_search MATCH ?)`
		}
		expr, err := search.Expr(database.EventSearchTokenize, query)
		if err != nil {
			return nil, err
		}
		args = append(args, expr)
	} else {
		q += ` AND state_key IS NULL AND type IN ('m.room.message', 'm.room.encrypted')`
	}
	if sender != "" {
		q += ` AND sender = ?`
		args = append(args, string(sender))
	}
	filter, args := database.SearchRoomFilter(roomIDs, args)
	q += " AND " + filter
	if ranked {
		q += ` ORDER BY event_search.rank, event.timestamp DESC, event.rowid DESC`
	} else {
		q += ` ORDER BY event.timestamp DESC, event.rowid DESC`
	}
	q += ` LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []database.EventRowID
	for rows.Next() {
		var rowID database.EventRowID
		if err := rows.Scan(&rowID); err != nil {
			return nil, err
		}
		ids = append(ids, rowID)
	}
	return ids, rows.Err()
}

// partialEventRowIDs returns the messages among the limit after the first
// offset that hold some of the words of query but not every one, or the
// characters of each word inside other words, in roomIDs or, when empty, in
// any joined room, and from sender when it is non-empty: the best fits first.
// more says others come after them. The messages with every word are
// searchEventRowIDs'.
func partialEventRowIDs(ctx context.Context, db *sql.DB, query string, roomIDs []id.RoomID, sender id.UserID, limit, offset int) (ids []database.EventRowID, more bool, err error) {
	every, err := search.Expr(database.EventSearchTokenize, query)
	if err != nil {
		return nil, false, err
	}
	// Find runs In again in each of its statements, so In reads only what
	// the indexes of event hold: a few times faster than reading each row.
	// Redacted and soft failed messages, which are few, are dropped from
	// what it finds.
	in, args := database.SearchRoomFilter(roomIDs, nil)
	in = `SELECT rowid FROM event WHERE ` + in
	if sender != "" {
		in += ` AND sender = ?`
		args = append(args, string(sender))
	}
	in += ` AND rowid NOT IN (SELECT rowid FROM event_search WHERE event_search MATCH ?)`
	args = append(args, every)
	hits, err := search.Find(ctx, db, search.Query{Table: "event_search", Text: query, In: in, Args: args, Limit: limit + 1, Offset: offset})
	if err != nil || len(hits) == 0 {
		return nil, false, err
	}
	if more = len(hits) > limit; more {
		hits = hits[:limit]
	}
	found := []any{msc.SoftFailed.Unstable}
	for _, h := range hits {
		found = append(found, h.RowID)
	}
	rows, err := db.QueryContext(ctx, `SELECT rowid FROM event WHERE redacted_by IS NULL AND unsigned ->> ? IS NULL AND rowid IN (`+strings.Repeat("?,", len(hits)-1)+`?)`, found...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	shown := make(map[int64]bool, len(hits))
	for rows.Next() {
		var rowID int64
		if err := rows.Scan(&rowID); err != nil {
			return nil, false, err
		}
		shown[rowID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	for _, h := range hits {
		if shown[h.RowID] {
			ids = append(ids, database.EventRowID(h.RowID))
		}
	}
	return ids, more, nil
}
