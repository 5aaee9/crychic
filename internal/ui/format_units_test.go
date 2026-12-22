// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "testing"

func TestFormatByteSizeUnitBoundaries(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{-1, ""},
		{0, ""},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1024*1024 - 1, "1024.0 KB"},
		{1024 * 1024, "1.0 MB"},
		{1024*1024*1024 - 1, "1024.0 MB"},
		{1024 * 1024 * 1024, "1.0 GB"},
	} {
		if got := formatByteSize(tc.n); got != tc.want {
			t.Errorf("formatByteSize(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
