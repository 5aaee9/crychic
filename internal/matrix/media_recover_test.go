// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"crychic/internal/connstate"
)

func TestClearTransientMediaFailures(t *testing.T) {
	t.Parallel()
	mm := NewMediaManager(nil, nil)
	mm.markNetworkFailed("offline", transientBackoff)
	mm.markFailed("missing", permanentBackoff)
	mm.markFailed("rate-limited", 30*time.Second)
	mm.markExternalFailed("external")
	mm.ClearTransientFailures()
	if _, ok := mm.failed["offline"]; ok {
		t.Error("a failure from a dropped connection survived recovery")
	}
	for _, key := range []string{"missing", "rate-limited", "external"} {
		if _, ok := mm.failed[key]; !ok {
			t.Errorf("%s media was retried after recovery before its backoff", key)
		}
	}
}

func TestNoteSyncOKReportsRecovery(t *testing.T) {
	t.Parallel()
	m := newNetMeter()
	defer m.stop()
	if m.noteSyncOK() {
		t.Error("a sync answer with no failures before it counted as a recovery")
	}
	m.failed()
	if !m.noteSyncOK() {
		t.Error("the first answer after a failed sync did not count as a recovery")
	}
	m.mu.Lock()
	m.startErr = connstate.Failure{State: connstate.Offline, Problem: connstate.ProblemNoNetwork}
	m.mu.Unlock()
	if !m.noteSyncOK() {
		t.Error("the first answer after a failed start did not count as a recovery")
	}
}
