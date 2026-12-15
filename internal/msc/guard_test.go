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

	"maunium.net/go/mautrix"
)

// mscIdentifier matches proposal-prefixed identifiers such as
// org.matrix.msc4553.forwarded, msc4354_sticky_key or
// ORG.MATRIX.MSC4140_DELAY_TOO_LARGE, also inside gjson paths and SQL.
var mscIdentifier = regexp.MustCompile(`[\w.\\-]*(?i:msc)[0-9]{3,}[\w.\\-]*`)

// allowedLiterals are proposal-prefixed identifiers in string literals and
// struct tags outside this package, as "path: identifier". The list only
// shrinks.
var allowedLiterals = []string{
	// gomuks' own RPC field, not a Matrix identifier.
	`internal/hicli/jsoncmd/params.go: msc4293_redact_events`,
}

// sourceFile is a non-test Go file of the module outside this package.
type sourceFile struct {
	rel  string
	fset *token.FileSet
	file *ast.File
}

func moduleSources(t *testing.T) []sourceFile {
	t.Helper()
	const root = "../.."
	var files []sourceFile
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
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		files = append(files, sourceFile{rel: filepath.ToSlash(rel), fset: fset, file: file})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestProposalIdentifiersLiveHere(t *testing.T) {
	var found []string
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				for _, ident := range mscIdentifier.FindAllString(lit.Value, -1) {
					found = append(found, src.rel+": "+ident)
				}
			}
			return true
		})
	}
	for _, lit := range found {
		if !slices.Contains(allowedLiterals, lit) {
			t.Errorf("%s: declare the identifier with define in internal/msc/mscNNNN.go and use the msc.Name, so its stable and unstable forms live in one place", lit)
		}
	}
	for _, lit := range allowedLiterals {
		if !slices.Contains(found, lit) {
			t.Errorf("stale allowedLiterals entry: %s", lit)
		}
	}
}

var specVersionConst = regexp.MustCompile(`^SpecV1([0-9]+)$`)

func TestSpecChecksAboveFloor(t *testing.T) {
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			m := specVersionConst.FindStringSubmatch(sel.Sel.Name)
			if !ok || pkg.Name != "mautrix" || m == nil {
				return true
			}
			if v := mautrix.MustParseSpecVersion("v1." + m[1]); !v.GreaterThan(Floor) {
				t.Errorf("%s: every supported homeserver advertises %s (msc.Floor %s), so this check always passes; remove it", src.fset.Position(sel.Pos()), v, Floor)
			}
			return true
		})
	}
}
