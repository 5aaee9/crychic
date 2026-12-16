// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package archtest checks that dependencies between internal packages only
// point downward: small policy packages never reach back into the engine,
// the account service or the UI.
package archtest

import (
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
)

const mod = "crychic/internal/"

// forbidden lists, for each package, the packages it must never depend on,
// directly or through another package.
var forbidden = map[string][]string{
	"backoff":   {"supervise", "connstate", "state", "hicli", "matrix", "ui"},
	"supervise": {"connstate", "state", "hicli", "matrix", "ui"},
	"netfault":  {"hicli", "matrix", "ui"},
	"netproxy":  {"hicli", "matrix", "ui"},
	"connstate": {"state", "hicli", "matrix", "ui"},
	"state":     {"matrix", "ui"},
	"hicli":     {"matrix", "ui"},
	"matrix":    {"ui"},
}

func TestDependenciesPointDown(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	// List with the tags this test was built with, so build-tagged files count.
	var tags string
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-tags" {
				tags = s.Value
			}
		}
	}
	for pkg, banned := range forbidden {
		out, err := exec.Command(goBin, "list", "-tags", tags, "-deps", mod+pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		deps := map[string]bool{}
		for _, line := range strings.Split(string(out), "\n") {
			deps[strings.TrimSpace(line)] = true
		}
		for _, b := range banned {
			if deps[mod+b] {
				t.Errorf("%s depends on %s, but dependencies must point downward", pkg, b)
			}
		}
	}
}
