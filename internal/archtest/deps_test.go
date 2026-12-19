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
	"dbguard":   {"config", "cache", "state", "hicli", "matrix", "ui"},
	"backoff":   {"supervise", "connstate", "state", "hicli", "matrix", "ui"},
	"supervise": {"connstate", "state", "hicli", "matrix", "ui"},
	"netfault":  {"hicli", "matrix", "ui"},
	"netproxy":  {"hicli", "matrix", "ui"},
	"connstate": {"state", "hicli", "matrix", "ui"},
	"state":     {"hicli", "matrix", "ui"},
	"hicli":     {"matrix", "ui"},
	"matrix":    {"ui"},
}

// forbiddenDirect lists exact packages or prefixes (ending in "/") that a
// package's production and test code must never import directly.
var forbiddenDirect = map[string][]string{
	"state": {
		mod + "hicli",
		mod + "hicli/",
		"maunium.net/go/mautrix",
		"maunium.net/go/mautrix/oauth",
	},
	"ui": {
		mod + "hicli",
		mod + "hicli/",
		"maunium.net/go/mautrix",
		"maunium.net/go/mautrix/oauth",
	},
}

func buildTags() string {
	// List with the tags this test was built with, so build-tagged files count.
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-tags" {
				return s.Value
			}
		}
	}
	return ""
}

func TestDependenciesPointDown(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	tags := buildTags()
	for pkg, banned := range forbidden {
		out, err := exec.Command(goBin, "list", "-tags", tags, "-deps", mod+pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		var deps []string
		for _, line := range strings.Split(string(out), "\n") {
			if p := strings.TrimSpace(line); p != "" {
				deps = append(deps, p)
			}
		}
		for _, b := range banned {
			prefix := mod + b + "/"
			for _, d := range deps {
				if d == mod+b || strings.HasPrefix(d, prefix) {
					t.Errorf("%s depends on %s, but dependencies must point downward", pkg, d)
				}
			}
		}
	}
}

func TestDirectImportBoundaries(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	tags := buildTags()
	const tmpl = "{{range .Imports}}{{.}}\n{{end}}{{range .TestImports}}{{.}}\n{{end}}{{range .XTestImports}}{{.}}\n{{end}}"
	for pkg, banned := range forbiddenDirect {
		out, err := exec.Command(goBin, "list", "-tags", tags, "-f", tmpl, mod+pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			imp := strings.TrimSpace(line)
			if imp == "" {
				continue
			}
			for _, rule := range banned {
				if strings.HasSuffix(rule, "/") && strings.HasPrefix(imp, rule) || imp == rule {
					t.Errorf("%s directly imports forbidden package %s", pkg, imp)
				}
			}
		}
	}
}
