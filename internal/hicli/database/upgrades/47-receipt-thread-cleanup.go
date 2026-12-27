// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV47 = dbutil.WrapUpgrade(-1, 47, 47, "Normalize thread receipts and expand receipt event index", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	for _, stmt := range []string{
		`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp)
		SELECT rc.room_id, rc.user_id, rc.receipt_type, e.relates_to, rc.event_id, rc.timestamp
		FROM receipt rc
		JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		WHERE rc.thread_id = ''
		  AND e.relation_type = 'm.thread'
		  AND COALESCE(e.relates_to, '') <> ''
		ON CONFLICT (room_id, user_id, receipt_type, thread_id) DO UPDATE
			SET event_id = excluded.event_id,
			    timestamp = excluded.timestamp
			WHERE excluded.timestamp > receipt.timestamp`,
		`DELETE FROM receipt
		WHERE thread_id = ''
		  AND EXISTS (
			SELECT 1
			FROM event e
			WHERE e.room_id = receipt.room_id
			  AND e.event_id = receipt.event_id
			  AND e.relation_type = 'm.thread'
			  AND COALESCE(e.relates_to, '') <> ''
		)`,
		`DROP INDEX IF EXISTS receipt_event_idx`,
		`CREATE INDEX receipt_event_idx ON receipt (room_id, event_id, receipt_type, thread_id)`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
})
