// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package archtest checks that dependencies between internal packages only
// point downward: small policy packages never reach back into the engine,
// the account service or the UI.
package archtest

import (
	"os/exec"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

const mod = "crychic/internal/"

// forbidden lists, for each package, the packages it must never depend on,
// directly or through another package.
var forbidden = map[string][]string{
	"dbguard":          {"config", "cache", "state", "hicli", "matrix", "ui"},
	"backoff":          {"supervise", "connstate", "state", "hicli", "matrix", "ui"},
	"supervise":        {"connstate", "state", "hicli", "matrix", "ui"},
	"netfault":         {"hicli", "matrix", "ui"},
	"netproxy":         {"hicli", "matrix", "ui"},
	"connfail":         {"state", "hicli", "matrix", "ui"},
	"state":            {"config", "netproxy", "hicli", "matrix", "ui"},
	"hicli":            {"custody", "matrix", "ui"},
	"custody":          {"state", "matrix", "ui"},
	"matrix":           {"translation", "transcription", "ui"},
	"transcription":    {"config", "cache", "state", "hicli", "matrix", "ui"},
	"mediacodec":       {"config", "cache", "state", "hicli", "matrix", "ui", "rtc", "voicemsg"},
	"mediacodec/pixel": {"config", "cache", "state", "hicli", "matrix", "ui", "rtc", "voicemsg"},
	"mediacodec/opus":  {"config", "cache", "state", "hicli", "matrix", "ui", "rtc", "voicemsg"},
	"mediacodec/pcm":   {"config", "cache", "state", "hicli", "matrix", "ui", "rtc", "voicemsg"},
	"mxrich":           {"config", "cache", "state", "hicli", "ui"},
}

// matrixFeatures is ordered from dependencies to their consumers.
var matrixFeatures = []string{"matrix/mxerr", "matrix/lru", "matrix/delayed", "matrix/uia", "matrix/media", "matrix/conn", "matrix/identity", "matrix/trust", "matrix/presence", "matrix/sticky", "matrix/roomstate", "matrix/calls"}

// mediaCodecOwner is the one package, with its subpackages, whose
// production code may import the codecs in mediaCodecImports; every other package goes through it, so
// all of Crychic reads and writes media the same way.
const mediaCodecOwner = mod + "mediacodec"

// mediaCodecImports are the image codec and scaler packages
// mediaCodecOwner and its subpackages wrap.
var mediaCodecImports = []string{
	"image/gif",
	"image/jpeg",
	"image/png",
	"golang.org/x/image/bmp",
	"golang.org/x/image/draw",
	"golang.org/x/image/webp",
}

// forbiddenDirect lists exact packages or prefixes (ending in "/") that a
// package's production and test code must never import directly.
var forbiddenDirect = map[string][]string{
	"matrix": {
		"github.com/nsgo-dev/nsgo/base/richeditor",
	},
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

func TestConnectionValuesStayIndependent(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	const pkg = mod + "connstate"
	out, err := exec.Command(goBin, "list", "-tags", buildTags(), "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", pkg).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep != pkg {
			t.Errorf("%s depends on %s", pkg, dep)
		}
	}
}

func listDeps(t *testing.T, goBin, tags, pkg string) []string {
	t.Helper()
	out, err := exec.Command(goBin, "list", "-tags", tags, "-deps", mod+pkg).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pkg, err)
	}
	return strings.Fields(string(out))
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

func TestMatrixFeaturesStayBelowMatrix(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	tags := buildTags()
	for i, pkg := range matrixFeatures {
		banned := matrixFeatures[i+1:]
		deps := listDeps(t, goBin, tags, pkg)
		for _, b := range append([]string{"matrix"}, banned...) {
			if slices.Contains(deps, mod+b) {
				t.Errorf("%s depends on %s, but dependencies must point downward", pkg, b)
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

func TestMediaCodecsStayInMediaCodec(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not found")
	}
	const tmpl = "{{.ImportPath}}{{range .Imports}} {{.}}{{end}}"
	out, err := exec.Command(goBin, "list", "-tags", buildTags(), "-f", tmpl, "crychic/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pkg := fields[0]
		if pkg == mediaCodecOwner || strings.HasPrefix(pkg, mediaCodecOwner+"/") {
			continue
		}
		for _, imp := range fields[1:] {
			for _, codec := range mediaCodecImports {
				if imp == codec {
					t.Errorf("%s imports %s; decode and encode media through %s instead", pkg, imp, mediaCodecOwner)
				}
			}
		}
	}
}
