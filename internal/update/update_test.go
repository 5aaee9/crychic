// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package update

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/nsgo-dev/nsgo/updater"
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
		cfg, got := Config(tc.channel, tc.keys)
		if got != tc.want {
			t.Errorf("Config(%q, %d keys) enabled = %v, want %v", tc.channel, len(tc.keys), got, tc.want)
			continue
		}
		if !got {
			continue
		}
		for _, ch := range []string{"beta", "canary"} {
			takes, ok := cfg.Channels[ch]
			if !ok || len(takes) != 0 {
				t.Errorf("Config(%q).Channels[%q] = %v (present=%v), want empty slice", tc.channel, ch, takes, ok)
			}
		}
	}
}

func TestPolicy(t *testing.T) {
	t.Cleanup(func() { lookPath = exec.LookPath })
	direct := updater.Origin{Kind: updater.OriginPackage, Manager: "dpkg", Package: "crychic", Direct: true}
	for _, tc := range []struct {
		name   string
		origin updater.Origin
		pkexec bool
		want   updater.Action
	}{
		{"probe failed without owner", updater.Origin{Kind: updater.OriginUnknown}, true, updater.ActionPage},
		{"probe failed with owner", updater.Origin{Kind: updater.OriginUnknown, Manager: "dpkg", Package: "crychic"}, true, updater.ActionNone},
		{"direct deb", direct, true, updater.ActionPackage},
		{"direct deb without pkexec", direct, false, updater.ActionPage},
		{"unmarked pacman", updater.Origin{Kind: updater.OriginPackage, Manager: "pacman", Package: "crychic-bin"}, true, updater.ActionNone},
	} {
		lookPath = func(string) (string, error) {
			if tc.pkexec {
				return "/usr/bin/pkexec", nil
			}
			return "", errors.New("not found")
		}
		if got := policy(tc.origin); got != tc.want {
			t.Errorf("%s: policy = %v, want %v", tc.name, got, tc.want)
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
