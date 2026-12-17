// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"go/ast"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"crychic/internal/spec"
)

// vendorName matches the Matrix implementations whose behaviour Crychic
// works around or matches.
var vendorName = regexp.MustCompile(`\b(Synapse|Element|Continuwuity|conduwuit|Conduit|Tuwunel|Dendrite|Famedly|FluffyChat|Commet|Beeper|Nheko|Cinny)\b`)

var (
	compatTag = regexp.MustCompile(`compat\(([^)]*)\)`)
	// compatRef is an MSC (msc4095), an upstream issue
	// (matrix-org/synapse#4780) or, when there is none, the implementation
	// (synapse, element-x).
	compatRef = regexp.MustCompile(`^(msc[0-9]+|[\w.-]+/[\w.-]+#[0-9]+|[a-z0-9]+(-[a-z0-9]+)*)$`)
)

func TestKeepRefs(t *testing.T) {
	for _, p := range All() {
		for _, n := range p.names {
			if n.Keep != "" && !compatRef.MatchString(n.Keep) {
				t.Errorf("%s: Keep %q of %q names no MSC, issue (owner/repo#123) or implementation", p, n.Keep, n.Unstable)
			}
		}
	}
}

func TestCompatTags(t *testing.T) {
	registered := make(map[string]*Proposal)
	for _, p := range All() {
		registered["msc"+strconv.Itoa(p.Number)] = p
	}
	for _, src := range moduleSources(t) {
		if ast.IsGenerated(src.file) {
			continue
		}
		for _, cg := range src.file.Comments {
			text := cg.Text()
			pos := src.fset.Position(cg.Pos())
			tags := compatTag.FindAllStringSubmatch(text, -1)
			if len(tags) == 0 {
				if v := vendorName.FindString(text); v != "" {
					t.Errorf("%s: the comment names %s; mark the code it explains with compat(<ref>), where ref is an upstream issue, an MSC or the implementation", pos, v)
				}
				continue
			}
			for _, tag := range tags {
				ref := tag[1]
				if !compatRef.MatchString(ref) {
					t.Errorf("%s: compat(%s) names no MSC (msc4095), issue (owner/repo#123) or implementation (synapse)", pos, ref)
					continue
				}
				if !strings.HasPrefix(ref, "msc") {
					continue
				}
				p := registered[ref]
				switch {
				case p == nil:
					t.Errorf("%s: compat(%s) names an MSC missing from internal/msc; register it", pos, ref)
				case p.Status == Released && !p.Spec.GreaterThan(spec.Floor):
					t.Errorf("%s: compat(%s) works around %s, which every supported homeserver has (Floor %s); remove the workaround", pos, ref, p, spec.Floor)
				}
			}
		}
	}
}
