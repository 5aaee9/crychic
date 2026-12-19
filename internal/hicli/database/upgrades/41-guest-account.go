// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV41 = dbutil.WrapUpgrade(-1, 41, 41, "Add is_guest column to account", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	var exists bool
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info('account') WHERE name='is_guest')").Scan(&exists)
	if err != nil || exists {
		return err
	}
	_, err = db.Exec(ctx, "ALTER TABLE account ADD COLUMN is_guest INTEGER NOT NULL DEFAULT 0")
	return err
})
