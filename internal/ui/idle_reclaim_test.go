// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestReclaimWaitsForAPause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scene reclaimScene
		wait  time.Duration
		ok    bool
	}{
		{"focused and in use", reclaimScene{lifecycle: core.LifecycleActive, quiet: 20 * time.Second, active: true}, 40 * time.Second, true},
		{"focused and left alone", reclaimScene{lifecycle: core.LifecycleActive, quiet: 2 * time.Minute, active: true}, 0, true},
		{"behind another window", reclaimScene{lifecycle: core.LifecycleInactive, quiet: 10 * time.Second, active: true}, 20 * time.Second, true},
		{"hidden", reclaimScene{lifecycle: core.LifecycleBackground, quiet: 10 * time.Second, active: true}, 0, true},
		{"in a call", reclaimScene{lifecycle: core.LifecycleBackground, quiet: time.Hour, active: true, inCall: true}, 0, false},
		{"nothing happened since the last reclaim", reclaimScene{lifecycle: core.LifecycleBackground, quiet: time.Hour}, 0, false},
	} {
		wait, ok := reclaimWait(tc.scene)
		if wait != tc.wait || ok != tc.ok {
			t.Errorf("%s: reclaimWait = %v, %v; want %v, %v", tc.name, wait, ok, tc.wait, tc.ok)
		}
	}
}
