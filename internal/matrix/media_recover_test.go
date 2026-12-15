// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
)

func TestClearTransientMediaFailures(t *testing.T) {
	mm := NewMediaManager(nil, nil)
	mm.markFailed("offline", transientBackoff)
	mm.markFailed("missing", permanentBackoff)
	mm.ClearTransientFailures()
	if _, ok := mm.failed["offline"]; ok {
		t.Error("a failure from a dropped connection survived recovery")
	}
	if _, ok := mm.failed["missing"]; !ok {
		t.Error("media the server does not have was retried after recovery")
	}
}
