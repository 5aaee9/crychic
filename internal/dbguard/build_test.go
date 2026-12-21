// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dbguard_test

import (
	"testing"

	"crychic/internal/dbguard"
)

func TestBuildVersionParsingAndOrdering(t *testing.T) {
	t.Parallel()
	for _, dev := range []string{"", " ", "0", " 0 ", "0.0.0", " 0.0.0 "} {
		if !dbguard.IsDevelopmentBuild(dev) {
			t.Errorf("IsDevelopmentBuild(%q) = false, want true", dev)
		}
		if _, err := dbguard.ParseBuild(dev); err == nil {
			t.Errorf("ParseBuild(%q) succeeded, want error", dev)
		}
	}
	for _, bad := range []string{"abc", "2027..1", "2027.-1.0", "2027.1.a", ".1"} {
		if _, err := dbguard.ParseBuild(bad); err == nil {
			t.Errorf("ParseBuild(%q) succeeded, want error", bad)
		}
	}
	// Mirrors nix/dev/checks/version.nix chronological ordering across channels.
	ordered := []string{
		"2026.1231.235959",
		"2027.101.0",
		"2027.105.93005",
		"2027.105.93006",
		"2027.210.0",
		"2027.1218.143005",
	}
	for i := 0; i < len(ordered)-1; i++ {
		c, err := dbguard.CompareBuildStrings(ordered[i], ordered[i+1])
		if err != nil || c >= 0 {
			t.Fatalf("CompareBuildStrings(%q, %q) = (%d, %v), want < 0", ordered[i], ordered[i+1], c, err)
		}
		c, err = dbguard.CompareBuildStrings(ordered[i+1], ordered[i])
		if err != nil || c <= 0 {
			t.Fatalf("CompareBuildStrings(%q, %q) = (%d, %v), want > 0", ordered[i+1], ordered[i], c, err)
		}
	}
	if c, err := dbguard.CompareBuildStrings("2027.101.0", "2027.101"); err != nil || c != 0 {
		t.Fatalf("trailing zero comparison = (%d, %v), want (0, nil)", c, err)
	}
}
