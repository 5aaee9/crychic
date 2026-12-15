// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"go/ast"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	// mautrixPackages are the import names of mautrix packages.
	mautrixPackages = []string{"event", "mautrix", "id", "crypto"}
	// markedMautrixName matches mautrix identifiers that name a proposal or
	// vendor extension, such as event.StateMSC4391BotCommand.
	markedMautrixName = regexp.MustCompile(`MSC[0-9]+|Unstable|Beeper`)
	// markedField matches content and response fields mautrix names after
	// one, such as MSC4293RedactEvents or UnstableDelayID.
	markedField = regexp.MustCompile(`^(MSC[0-9]+|Unstable|Beeper)[A-Z0-9]`)
)

// unregisteredMautrixNames carry a marker but belong to no single proposal.
var unregisteredMautrixNames = map[string]string{
	"UnstableFeatures": "the /versions map itself",
	"UnstableFeature":  "the /versions flag type, which TestVersionFlagsLiveHere covers",
}

func registeredMautrixNames() map[string]string {
	owners := make(map[string]string)
	for _, p := range All() {
		for _, name := range p.mautrix {
			owners[name] = p.String()
		}
	}
	for _, v := range vendors {
		for _, name := range v.mautrix {
			owners[name] = v.Name
		}
	}
	return owners
}

func TestMautrixIdentifiersRegistered(t *testing.T) {
	owners := registeredMautrixNames()
	used := make(map[string]bool)
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			var name string
			var marked bool
			switch n := n.(type) {
			case *ast.SelectorExpr:
				name = n.Sel.Name
				if x, ok := n.X.(*ast.Ident); ok && slices.Contains(mautrixPackages, x.Name) {
					marked = markedMautrixName.MatchString(name)
				} else {
					marked = markedField.MatchString(name)
				}
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok {
					name, marked = k.Name, markedField.MatchString(k.Name)
				}
			}
			used[name] = true
			if !marked || owners[name] != "" || unregisteredMautrixNames[name] != "" {
				return true
			}
			if x, ok := n.(*ast.SelectorExpr); ok {
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "mautrix" && strings.HasPrefix(name, "Feature") {
					return true // TestVersionFlagsLiveHere reports these.
				}
			}
			t.Errorf("%s: %s implements a proposal or vendor extension; list it with uses(...) on its proposal or vendor in internal/msc", src.fset.Position(n.Pos()), name)
			return true
		})
	}
	for name, owner := range owners {
		if !used[name] {
			t.Errorf("%s lists %s with uses(...), but nothing outside internal/msc uses it", owner, name)
		}
	}
}
