// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package update

import (
	"testing"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
)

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

// A malformed key would leave every official build unable to verify its feed.
func TestPublicKeysParse(t *testing.T) {
	for _, k := range publicKeys {
		if _, err := updatekey.ParsePublic(k); err != nil {
			t.Error(err)
		}
	}
}
