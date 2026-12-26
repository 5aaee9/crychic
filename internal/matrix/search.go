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
