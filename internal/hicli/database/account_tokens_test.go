// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database_test

import (
	"testing"

	"crychic/internal/dbguard"
	"crychic/internal/hicli/database"
)

func TestAccountTokenUpgradesStrictCompat(t *testing.T) {
	dbguard.AssertStrictCompat(t, database.AccountTokenUpgrades)
}
