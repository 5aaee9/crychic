// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

// upgradeV43 advances version and compat to 43 so existing v42 databases whose
// compat was recorded as 10 can no longer be opened by older builds.
var upgradeV43 = dbutil.WrapUpgrade(-1, 43, 43, "Disallow database downgrade", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error {
	return nil
})
