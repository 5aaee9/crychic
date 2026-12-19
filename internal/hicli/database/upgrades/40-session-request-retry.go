// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV40 = dbutil.WrapUpgrade(-1, 40, 40, "Back off between failed key backup fetches and key requests", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	for _, column := range []string{"attempts", "next_attempt_at"} {
		var exists bool
		err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pragma_table_info('session_request') WHERE name=$1)`, column).Scan(&exists)
		if err != nil {
			return err
		} else if exists {
			continue
		}
		if _, err = db.Exec(ctx, "ALTER TABLE session_request ADD COLUMN "+column+" INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	return nil
})
