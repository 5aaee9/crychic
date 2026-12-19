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

	"crychic/internal/spec"
)

// mscIdentifier matches proposal-prefixed identifiers such as
// org.matrix.msc4553.forwarded, msc4354_sticky_key or
// ORG.MATRIX.MSC4140_DELAY_TOO_LARGE, also inside gjson paths and SQL.
var mscIdentifier = regexp.MustCompile(`[\w.\\-]*(?i:msc)[0-9]{3,}[\w.\\-]*`)

// vendorIdentifier matches reverse-DNS namespaced identifiers such as
// im.ponies.room_emotes or io.element.synapse.soft_failed: a top-level
// domain, then a domain label, then at least one more label. Host names
// such as api.example.com end in a top-level domain and do not match.
var (
	vendorIdentifier = regexp.MustCompile(`\b([a-z]{2,})\.[a-z0-9-]+\.[\w.-]*\w`)
	topLevelDomains  = strings.Fields(`com org net io im dev app chat page moe gay fi uk us de fr nl eu me
		xyz so sh rs ai cc ca ch at be se no dk pl cz jp cn tw kr ru info tech social club space
		computer systems network zone gg tv to co is it es pt au nz in br ee lv lt fyi link`)
)

// allowedNamespaces are vendor namespaces that may appear anywhere.
var allowedNamespaces = map[string]string{
	"com.apple.":   "macOS file attributes, not Matrix",
	"moe.crychic.": "Crychic's own local markers, never sent to other clients",
	"org.gnome.":   "GSettings schemas, not Matrix",
	"org.gtk.":     "GSettings schemas, not Matrix",
}

// allowedLiterals are namespaced identifiers in string literals and struct
// tags outside this package, as "path: identifier". The list only shrinks.
var allowedLiterals = []string{
	// gomuks' own RPC field, not a Matrix identifier.
	`internal/hicli/jsoncmd/params.go: msc4293_redact_events`,
}

// namespacedIdentifiers lists the proposal-prefixed and vendor-namespaced
// identifiers in a string literal's source text.
func namespacedIdentifiers(lit string) []string {
	idents := mscIdentifier.FindAllString(lit, -1)
	for _, m := range vendorIdentifier.FindAllStringSubmatch(strings.ReplaceAll(lit, "\\", ""), -1) {
		labels := strings.Split(m[0], ".")
		if !slices.Contains(topLevelDomains, m[1]) || slices.Contains(topLevelDomains, labels[len(labels)-1]) {
			continue
		}
		allowed := false
		for prefix := range allowedNamespaces {
			allowed = allowed || strings.HasPrefix(m[0], prefix)
		}
		if !allowed && !slices.ContainsFunc(idents, func(s string) bool { return strings.Contains(strings.ReplaceAll(s, "\\", ""), m[0]) }) {
			idents = append(idents, m[0])
		}
	}
	return idents
}

// sourceFile is a non-test Go file of the module outside this package and
// internal/spec.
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
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || rel == "refs" || rel == "result" || rel == filepath.Join("internal", "msc") || rel == filepath.Join("internal", "spec")) {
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

func TestAllowedNamespacesInUse(t *testing.T) {
	used := make(map[string]bool)
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				for prefix := range allowedNamespaces {
					used[prefix] = used[prefix] || strings.Contains(lit.Value, prefix)
				}
			}
			return true
		})
	}
	for prefix := range allowedNamespaces {
		if !used[prefix] {
			t.Errorf("stale allowedNamespaces entry: %s", prefix)
		}
	}
}

func TestNamespacedIdentifiersLiveHere(t *testing.T) {
	var found []string
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				for _, ident := range namespacedIdentifiers(lit.Value) {
					if !slices.Contains(found, src.rel+": "+ident) {
						found = append(found, src.rel+": "+ident)
					}
				}
			}
			return true
		})
	}
	for _, lit := range found {
		if !slices.Contains(allowedLiterals, lit) {
			t.Errorf("%s: declare the identifier with define in internal/msc (mscNNNN.go for a proposal, vendor_*.go for a vendor extension) and use the msc.Name, so its forms live in one place", lit)
		}
	}
	for _, lit := range allowedLiterals {
		if !slices.Contains(found, lit) {
			t.Errorf("stale allowedLiterals entry: %s", lit)
		}
	}
}

func TestVersionFlagsLiveHere(t *testing.T) {
	for _, src := range moduleSources(t) {
		ast.Inspect(src.file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "mautrix" && (sel.Sel.Name == "UnstableFeature" || strings.HasPrefix(sel.Sel.Name, "Feature") || strings.HasPrefix(sel.Sel.Name, "BeeperFeature")) {
				t.Errorf("%s: declare /versions flags in internal/msc with feature or adopt on their proposal, so the floor check sees them", src.fset.Position(sel.Pos()))
			}
			return true
		})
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
			if v := mautrix.MustParseSpecVersion("v1." + m[1]); !v.GreaterThan(spec.Floor) {
				t.Errorf("%s: every supported homeserver advertises %s (spec.Floor %s), so this check always passes; remove it", src.fset.Position(sel.Pos()), v, spec.Floor)
			}
			return true
		})
	}
}
