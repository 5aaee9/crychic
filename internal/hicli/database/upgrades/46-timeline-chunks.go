// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV46 = dbutil.WrapUpgrade(-1, 46, 46, "Store room timelines as linked item and gap chunks", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS timeline_chunk (
			id         INTEGER PRIMARY KEY,
			room_id    TEXT    NOT NULL,
			prev_chunk INTEGER,
			next_chunk INTEGER,
			kind       INTEGER NOT NULL CHECK (kind IN (0, 1)),
			prev_batch TEXT,
			next_batch TEXT,
			sort_rank  INTEGER NOT NULL,

			CONSTRAINT timeline_chunk_room_fkey FOREIGN KEY (room_id) REFERENCES room (room_id) ON DELETE CASCADE
		) STRICT`,
		`CREATE UNIQUE INDEX IF NOT EXISTS timeline_chunk_room_rank_idx ON timeline_chunk (room_id, sort_rank)`,
		`CREATE INDEX IF NOT EXISTS timeline_chunk_room_kind_rank_idx ON timeline_chunk (room_id, kind, sort_rank)`,
		`CREATE TABLE IF NOT EXISTS timeline_item (
			room_id     TEXT    NOT NULL,
			chunk_id    INTEGER NOT NULL,
			seq         INTEGER NOT NULL,
			event_rowid INTEGER NOT NULL,

			PRIMARY KEY (chunk_id, seq),
			CONSTRAINT timeline_item_room_fkey  FOREIGN KEY (room_id)     REFERENCES room (room_id) ON DELETE CASCADE,
			CONSTRAINT timeline_item_chunk_fkey FOREIGN KEY (chunk_id)    REFERENCES timeline_chunk (id) ON DELETE CASCADE,
			CONSTRAINT timeline_item_event_fkey FOREIGN KEY (event_rowid) REFERENCES event (rowid) ON DELETE CASCADE,
			CONSTRAINT timeline_item_event_uniq UNIQUE (event_rowid)
		) STRICT`,
		`CREATE INDEX IF NOT EXISTS timeline_item_room_idx ON timeline_item (room_id)`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return err
		}
	}

	var hasLegacy bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'timeline')`).Scan(&hasLegacy); err != nil {
		return err
	}
	if hasLegacy {
		for _, stmt := range []string{
			`INSERT INTO timeline_chunk (room_id, kind, sort_rank)
			SELECT DISTINCT room_id, 0, 0
			FROM timeline
			WHERE room_id NOT IN (SELECT room_id FROM timeline_chunk)`,
			`INSERT OR IGNORE INTO timeline_item (room_id, chunk_id, seq, event_rowid)
			SELECT t.room_id, c.id, t.rowid, t.event_rowid
			FROM timeline t
			JOIN timeline_chunk c ON c.room_id = t.room_id AND c.kind = 0 AND c.sort_rank = 0`,
			`DROP TABLE timeline`,
		} {
			if _, err := db.Exec(ctx, stmt); err != nil {
				return err
			}
		}
	}

	// Migrate non-complete room.prev_batch tokens to leading gap chunks and retire the column.
	for _, stmt := range []string{
		`INSERT INTO timeline_chunk (room_id, next_chunk, kind, prev_batch, sort_rank)
		SELECT r.room_id,
		       (SELECT c.id FROM timeline_chunk c WHERE c.room_id = r.room_id ORDER BY c.sort_rank ASC LIMIT 1),
		       1,
		       r.prev_batch,
		       COALESCE((SELECT MIN(c.sort_rank) - 1048576 FROM timeline_chunk c WHERE c.room_id = r.room_id), -1048576)
		FROM room r
		WHERE COALESCE(r.prev_batch, '') <> 'moe.crychic.pagination_complete'
		  AND (
		      COALESCE(r.prev_batch, '') <> ''
		      OR EXISTS (SELECT 1 FROM timeline_chunk c WHERE c.room_id = r.room_id)
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM timeline_chunk g
		      WHERE g.room_id = r.room_id AND g.kind = 1 AND g.prev_chunk IS NULL
		  )`,
		`UPDATE timeline_chunk
		SET prev_chunk = (
			SELECT g.id FROM timeline_chunk g
			WHERE g.room_id = timeline_chunk.room_id AND g.kind = 1 AND g.next_chunk = timeline_chunk.id
		)
		WHERE prev_chunk IS NULL
		  AND EXISTS (
			SELECT 1 FROM timeline_chunk g
			WHERE g.room_id = timeline_chunk.room_id AND g.kind = 1 AND g.next_chunk = timeline_chunk.id
		)`,
		`UPDATE room SET prev_batch = '' WHERE prev_batch IS NOT NULL AND prev_batch <> ''`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
})
