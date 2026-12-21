// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dbguard

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrAppDowngrade reports that the data directory was already used by a
// newer Crychic build.
var ErrAppDowngrade = errors.New("data directory was already used by a newer build")

// AppDowngradeError describes a launch whose build is older than the highest
// build recorded for the data directory.
type AppDowngradeError struct {
	CurrentBuild    string
	CurrentVersion  string
	RecordedBuild   string
	RecordedVersion string
	Source          string
}

func (e *AppDowngradeError) Error() string {
	recorded := e.RecordedBuild
	if e.RecordedVersion != "" {
		recorded = fmt.Sprintf("%s (%s)", e.RecordedVersion, e.RecordedBuild)
	}
	current := e.CurrentBuild
	if e.CurrentVersion != "" {
		current = fmt.Sprintf("%s (%s)", e.CurrentVersion, e.CurrentBuild)
	}
	return fmt.Sprintf("%s: running %s, data requires at least %s", ErrAppDowngrade, current, recorded)
}

func (e *AppDowngradeError) Unwrap() error {
	return ErrAppDowngrade
}

// BuildVersion holds a parsed dotted-integer build number such as
// YYYY.MMDD.HHMMSS.
type BuildVersion struct {
	Raw   string
	Parts []uint64
}

// IsDevelopmentBuild reports whether build represents an unnumbered or
// development build (empty, "0", or "0.0.0", the nsgo default when
// nsgo.yaml omits version and build_number).
func IsDevelopmentBuild(build string) bool {
	trimmed := strings.TrimSpace(build)
	return trimmed == "" || trimmed == "0" || trimmed == "0.0.0"
}

// ParseBuild parses a non-development dotted-integer build number.
// Development builds (empty, "0", or "0.0.0") return an error.
func ParseBuild(build string) (BuildVersion, error) {
	trimmed := strings.TrimSpace(build)
	if IsDevelopmentBuild(trimmed) {
		return BuildVersion{}, fmt.Errorf("development build %q has no release build number", build)
	}
	segments := strings.Split(trimmed, ".")
	parts := make([]uint64, len(segments))
	for i, seg := range segments {
		if seg == "" {
			return BuildVersion{}, fmt.Errorf("invalid build number %q", build)
		}
		n, err := strconv.ParseUint(seg, 10, 64)
		if err != nil {
			return BuildVersion{}, fmt.Errorf("invalid build number %q: %w", build, err)
		}
		parts[i] = n
	}
	return BuildVersion{Raw: trimmed, Parts: parts}, nil
}

// CompareBuilds compares two dotted-integer build numbers numerically,
// treating missing trailing segments as zero (matching Apple/Nix version
// ordering).
func CompareBuilds(a, b BuildVersion) int {
	n := max(len(a.Parts), len(b.Parts))
	for i := range n {
		var av, bv uint64
		if i < len(a.Parts) {
			av = a.Parts[i]
		}
		if i < len(b.Parts) {
			bv = b.Parts[i]
		}
		if c := cmp.Compare(av, bv); c != 0 {
			return c
		}
	}
	return 0
}

// CompareBuildStrings parses and compares two release build numbers.
func CompareBuildStrings(a, b string) (int, error) {
	pa, err := ParseBuild(a)
	if err != nil {
		return 0, err
	}
	pb, err := ParseBuild(b)
	if err != nil {
		return 0, err
	}
	return CompareBuilds(pa, pb), nil
}
