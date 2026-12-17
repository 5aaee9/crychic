// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"go/ast"
	"go/token"
	"slices"
	"testing"

	"crychic/internal/spec"
)

// registeredForms lists every form of every registered proposal's names.
func registeredForms() []string {
	var out []string
	for _, p := range All() {
		for _, n := range p.names {
			out = append(out, n.Reads()...)
		}
	}
	return out
}

func TestReleasedNamesBelongToTheirSections(t *testing.T) {
	for _, p := range All() {
		if p.Status != Released || p.Spec.GreaterThan(spec.Target) {
			continue
		}
		for _, n := range p.names {
			if n.Stable != "" && n.Section() == nil {
				t.Errorf("%s is in %s, but none of the sections it amends names %s: amend the section that defines it", p, p.Spec, n.Stable)
			}
		}
	}
}

func TestSpecNamesHaveAnOrigin(t *testing.T) {
	forms := registeredForms()
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			for _, name := range spec.NamesIn(lit.Value) {
				switch {
				case spec.Released(name), slices.Contains(forms, name):
				case spec.Upcoming(name):
					t.Errorf("%s: %s is only on the spec's main branch: declare it with define on the MSC that adds it", src.fset.Position(lit.Pos()), name)
				default:
					t.Errorf("%s: the spec %s does not name %s: declare it with define on its MSC", src.fset.Position(lit.Pos()), spec.Target, name)
				}
			}
			return true
		})
	}
}
