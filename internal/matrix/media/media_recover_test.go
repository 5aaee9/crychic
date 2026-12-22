// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"testing"
	"time"
)

func TestClearTransientMediaFailures(t *testing.T) {
	t.Parallel()
	mm := New(nil, nil)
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
