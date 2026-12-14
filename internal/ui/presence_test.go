// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"crychic/internal/config"
)

func TestTrackIdleIgnoresAccountRevChurnAndRespondsToPrefChange(t *testing.T) {
	a, _, _, _, drv := newMultiAccountTestApp(t)

	sentinel := time.Now().Add(-time.Hour).UnixNano()
	a.activity.last.Store(sentinel)
	a.activity.idle = true

	// Routine sync/message updates bump accountRev without changing idle targets.
	a.bumpAccountRev()
	drv.Settle()

	if !a.activity.idle || a.activity.last.Load() != sentinel {
		t.Fatalf("accountRev reset idle tracking: idle=%v last=%d want %d", a.activity.idle, a.activity.last.Load(), sentinel)
	}

	// Changing presence prefs updates targets and resets idle tracking.
	a.setPresencePrefs(config.PresenceOnline, 5)
	drv.Settle()

	if a.activity.idle {
		t.Fatal("presence pref change did not reset idle tracking")
	}
}
