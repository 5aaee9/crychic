// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// mscIdentifier matches proposal-prefixed identifiers such as
// org.matrix.msc4553.forwarded, msc4354_sticky_key or
// ORG.MATRIX.MSC4140_DELAY_TOO_LARGE, also inside gjson paths and SQL.
var mscIdentifier = regexp.MustCompile(`[\w.\\-]*(?i:msc)[0-9]{3,}[\w.\\-]*`)

// allowedLiterals are proposal-prefixed identifiers in string literals and
// struct tags outside this package, as "path: identifier". The list only
// shrinks.
var allowedLiterals = []string{
	`internal/hicli/database/space.go: org.matrix.msc3230.space_order`,
	`internal/hicli/jsoncmd/params.go: msc4293_redact_events`,
	`internal/matrix/threads.go: org.matrix.msc3381.poll.response`,
	`internal/matrix/threads.go: org.matrix.msc3489.beacon`,
}

func TestProposalIdentifiersLiveHere(t *testing.T) {
	const root = "../.."
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || rel == "refs" || rel == "result" || rel == filepath.Join("internal", "msc")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				for _, ident := range mscIdentifier.FindAllString(lit.Value, -1) {
					found = append(found, filepath.ToSlash(rel)+": "+ident)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, lit := range found {
		if !slices.Contains(allowedLiterals, lit) {
			t.Errorf("proposal identifier outside internal/msc: %s", lit)
		}
	}
	for _, lit := range allowedLiterals {
		if !slices.Contains(found, lit) {
			t.Errorf("stale allowedLiterals entry: %s", lit)
		}
	}
}
