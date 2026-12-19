// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades_test

import (
	"testing"

	"crychic/internal/dbguard"
	"crychic/internal/hicli/database/upgrades"
)

func TestTableStrictCompat(t *testing.T) {
	dbguard.AssertStrictCompat(t, upgrades.Table)
}
