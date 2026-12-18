// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// searchEventRowIDs returns the newest messages, at most limit, that hold
// every word and every run of Chinese, Japanese or Korean in query, in roomIDs
// or, when empty, in any joined room. When sender is non-empty, only messages
// from sender are returned (and an empty query lists their newest messages).
func searchEventRowIDs(ctx context.Context, db *sql.DB, query string, roomIDs []id.RoomID, limit int) ([]database.EventRowID, error) {
	return searchEventRowIDsFiltered(ctx, db, query, roomIDs, "", limit, 0)
}

func searchEventRowIDsFiltered(ctx context.Context, db *sql.DB, query string, roomIDs []id.RoomID, sender id.UserID, limit, offset int) ([]database.EventRowID, error) {
	if offset < 0 {
		offset = 0
	}
	match, cjk := database.MatchQuery(query)
	if match == "" && sender == "" {
		return nil, nil
	}
	var args []any
	q := `SELECT rowid FROM event WHERE redacted_by IS NULL AND unsigned ->> ? IS NULL`
	args = append(args, msc.SoftFailed.Unstable)
	if match != "" {
		// A query of words alone may stand in gomuks' index, or, for a word
		// written against CJK text without a space, only in crychic_search.
		cond := `rowid IN (SELECT rowid FROM crychic_search WHERE crychic_search MATCH ?)`
		args = append(args, match)
		if !cjk {
			cond = `(` + cond + ` OR rowid IN (SELECT rowid FROM event_search WHERE event_search MATCH ?))`
			args = append(args, match)
		}
		q += " AND " + cond
	} else {
		q += ` AND state_key IS NULL AND type IN ('m.room.message', 'm.room.encrypted')`
	}
	if sender != "" {
		q += ` AND sender = ?`
		args = append(args, string(sender))
	}
	filter, args := database.SearchRoomFilter(roomIDs, args)
	q += " AND " + filter
	q += ` ORDER BY timestamp DESC LIMIT ? OFFSET ?`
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
