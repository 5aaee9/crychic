// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV42 = dbutil.WrapUpgrade(-1, 42, 10, "Refetch member lists of encrypted rooms after a sync gap", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	var exists bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pragma_table_info('room') WHERE name='member_list_stale')`).Scan(&exists)
	if err != nil || exists {
		return err
	}
	_, err = db.Exec(ctx, "ALTER TABLE room ADD COLUMN member_list_stale INTEGER NOT NULL DEFAULT false")
	return err
})
