// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package update

import "testing"

func TestConfigOnlyForOfficialSignedBuilds(t *testing.T) {
	keys := []string{"key"}
	for _, tc := range []struct {
		channel string
		keys    []string
		want    bool
	}{
		{"release", keys, true},
		{"beta", keys, true},
		{"canary", keys, true},
		{"", keys, false},
		{"nightly", keys, false},
		{"canary", nil, false},
	} {
		if _, got := Config(tc.channel, tc.keys); got != tc.want {
			t.Errorf("Config(%q, %d keys) enabled = %v, want %v", tc.channel, len(tc.keys), got, tc.want)
		}
	}
}
