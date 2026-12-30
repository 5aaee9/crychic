// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type parsedUIFile struct {
	name string
	file *ast.File
}

func parseProductionUIFiles(t *testing.T) (*token.FileSet, []parsedUIFile) {
	t.Helper()
	uiDir := filepath.Join("..", "ui")
	entries, err := os.ReadDir(uiDir)
	if err != nil {
		t.Fatalf("read %s: %v", uiDir, err)
	}
	fset := token.NewFileSet()
	var files []parsedUIFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(uiDir, name)
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		files = append(files, parsedUIFile{name: name, file: f})
	}
	if len(files) == 0 {
		t.Fatal("no production Go files found in internal/ui")
	}
	return fset, files
}

func checkExactAllowlist(t *testing.T, rule string, counts map[string]int, sites map[string][]string, allow map[string]int) {
	t.Helper()
	var names []string
	seen := make(map[string]struct{}, len(counts)+len(allow))
	for k := range counts {
		seen[k] = struct{}{}
	}
	for k := range allow {
		seen[k] = struct{}{}
	}
	for k := range seen {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		got := counts[name]
		want := allow[name]
		if got > want {
			t.Errorf("%s: %s has %d occurrence(s), allowlist permits %d:\n  %s", rule, name, got, want, strings.Join(sites[name], "\n  "))
		} else if got < want {
			t.Errorf("%s: stale allowlist for %s (got %d, allowlist says %d); tighten the allowlist", rule, name, got, want)
		}
	}
}

func isSelectorCall(call *ast.CallExpr, method string) (*ast.SelectorExpr, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return nil, false
	}
	return sel, true
}

func isCoreScopeType(expr ast.Expr) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "core" && sel.Sel.Name == "Scope"
}

// TestUIViewsDoNotReadGlobalRev ensures UI views subscribe to domain revision
// observers (a.observe*()) rather than the monolithic a.rev signal.
func TestUIViewsDoNotReadGlobalRev(t *testing.T) {
	fset, files := parseProductionUIFiles(t)
	counts := make(map[string]int)
	sites := make(map[string][]string)

	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			getSel, ok := isSelectorCall(call, "Get")
			if !ok {
				return true
			}
			revSel, ok := getSel.X.(*ast.SelectorExpr)
			if !ok || revSel.Sel.Name != "rev" {
				return true
			}
			counts[pf.name]++
			pos := fset.Position(call.Pos())
			sites[pf.name] = append(sites[pf.name], fmt.Sprintf("%s:%d", pf.name, pos.Line))
			return true
		})
	}

	checkExactAllowlist(t, "global a.rev.Get()", counts, sites, map[string]int{
		"host.go": 1, // observeDomain fallback when a test constructs App without domain signals
	})
}

// TestUINoBareAfterFunc ensures UI code schedules replaceable timers via
// scopeTimer / newDelayedFlag instead of raw cx.AfterFunc.
func TestUINoBareAfterFunc(t *testing.T) {
	fset, files := parseProductionUIFiles(t)
	counts := make(map[string]int)
	sites := make(map[string][]string)

	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := isSelectorCall(call, "AfterFunc")
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "context" {
				return true
			}
			counts[pf.name]++
			pos := fset.Position(call.Pos())
			sites[pf.name] = append(sites[pf.name], fmt.Sprintf("%s:%d", pf.name, pos.Line))
			return true
		})
	}

	checkExactAllowlist(t, "bare AfterFunc()", counts, sites, map[string]int{
		"scope_timer.go": 1, // underlying scopeTimer implementation
	})
}

// TestUINoGlobalAnimateLayout forbids tree-wide Scope.AnimateLayout calls so
// layout motion stays scoped to a container core.Ref.
func TestUINoGlobalAnimateLayout(t *testing.T) {
	fset, files := parseProductionUIFiles(t)

	for _, pf := range files {
		var scopeStack []map[string]bool
		var walk func(ast.Node)
		walk = func(node ast.Node) {
			if node == nil {
				return
			}
			pushed := false
			switch fn := node.(type) {
			case *ast.FuncDecl:
				scopes := make(map[string]bool)
				if fn.Type != nil && fn.Type.Params != nil {
					for _, field := range fn.Type.Params.List {
						if isCoreScopeType(field.Type) {
							for _, id := range field.Names {
								scopes[id.Name] = true
							}
						}
					}
				}
				scopeStack = append(scopeStack, scopes)
				pushed = true
			case *ast.FuncLit:
				scopes := make(map[string]bool)
				if fn.Type != nil && fn.Type.Params != nil {
					for _, field := range fn.Type.Params.List {
						if isCoreScopeType(field.Type) {
							for _, id := range field.Names {
								scopes[id.Name] = true
							}
						}
					}
				}
				scopeStack = append(scopeStack, scopes)
				pushed = true
			case *ast.CallExpr:
				if sel, ok := isSelectorCall(fn, "AnimateLayout"); ok {
					if ident, ok := sel.X.(*ast.Ident); ok {
						isScope := ident.Name == "cx" || strings.HasSuffix(ident.Name, "Cx")
						for i := len(scopeStack) - 1; i >= 0 && !isScope; i-- {
							if scopeStack[i][ident.Name] {
								isScope = true
							}
						}
						if isScope {
							pos := fset.Position(fn.Pos())
							t.Errorf("global Scope.AnimateLayout forbidden at %s:%d; scope to a container *core.Ref instead", pf.name, pos.Line)
						}
					}
				}
			}
			ast.Inspect(node, func(child ast.Node) bool {
				if child == nil || child == node {
					return true
				}
				switch child.(type) {
				case *ast.FuncDecl, *ast.FuncLit, *ast.CallExpr:
					walk(child)
					return false
				}
				return true
			})
			if pushed {
				scopeStack = scopeStack[:len(scopeStack)-1]
			}
		}
		walk(pf.file)
	}
}

// TestUINoDirectSetKeyboardFloor forbids raw surface-wide SetKeyboardFloor
// writes outside keyboard_floor.go; use scope-bound reserveKeyboardFloor instead.
func TestUINoDirectSetKeyboardFloor(t *testing.T) {
	fset, files := parseProductionUIFiles(t)
	counts := make(map[string]int)
	sites := make(map[string][]string)
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if _, ok := isSelectorCall(call, "SetKeyboardFloor"); ok {
				counts[pf.name]++
				pos := fset.Position(call.Pos())
				sites[pf.name] = append(sites[pf.name], fmt.Sprintf("%s:%d", pf.name, pos.Line))
			}
			return true
		})
	}
	checkExactAllowlist(t, "direct SetKeyboardFloor()", counts, sites, map[string]int{
		"keyboard_floor.go": 1, // underlying reserveKeyboardFloor implementation
	})
}

// TestUIOnLayoutAllowlist locks down every remaining OnLayout callback in
// internal/ui so geometry-driven layouts use LayoutBuilder / WatchScroll /
// List.ResizePolicy / OnContentLayout instead.
func TestUIOnLayoutAllowlist(t *testing.T) {
	fset, files := parseProductionUIFiles(t)
	counts := make(map[string]int)
	sites := make(map[string][]string)

	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			id, ok := kv.Key.(*ast.Ident)
			if !ok || id.Name != "OnLayout" {
				return true
			}
			counts[pf.name]++
			pos := fset.Position(kv.Pos())
			sites[pf.name] = append(sites[pf.name], fmt.Sprintf("%s:%d", pf.name, pos.Line))
			return true
		})
	}

	checkExactAllowlist(t, "OnLayout callback", counts, sites, map[string]int{
		"chat.go":           1, // timeline list viewport dimensions & deferred initial restore trigger
		"message_export.go": 1, // PNG export capture height measurement
		"message_row.go":    2, // trailing meta size observation + sticky avatar head body Y
	})
}

// TestUIPrimitivesStayDomainFree ensures extracted headless UI helpers stay
// free of Matrix, state, config, and hicli dependencies.
func TestUIPrimitivesStayDomainFree(t *testing.T) {
	_, files := parseProductionUIFiles(t)
	byName := make(map[string]*ast.File, len(files))
	for _, pf := range files {
		byName[pf.name] = pf.file
	}

	primitives := []string{
		"async_op.go",
		"back_stack.go",
		"catch_boundary.go",
		"chat_bottom_metrics.go",
		"chat_composer_attachments.go",
		"dialog_nav.go",
		"drag_select.go",
		"grid.go",
		"lightbox_viewport.go",
		"media_scrubber.go",
		"motion.go",
		"popup_shell.go",
		"scope_timer.go",
		"ui_context.go",
	}
	bannedPrefixes := []string{
		mod + "state",
		mod + "matrix",
		mod + "config",
		mod + "hicli",
		"maunium.net/go/mautrix",
	}

	for _, name := range primitives {
		f, ok := byName[name]
		if !ok {
			t.Errorf("expected UI primitive file %s not found; update allowlist if renamed or removed", name)
			continue
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			for _, banned := range bannedPrefixes {
				if path == banned || strings.HasPrefix(path, banned+"/") {
					t.Errorf("UI primitive %s must not import domain package %q", name, path)
				}
			}
		}
	}
}

// bridgedThemeRoles matches the 31 semantic roles bridged in internal/theme/roles.go
// via theme.Color* tokens.
var bridgedThemeRoles = map[string]bool{
	"Rail":          true,
	"Sidebar":       true,
	"View":          true,
	"Card":          true,
	"Popover":       true,
	"Field":         true,
	"Fill":          true,
	"FillStrong":    true,
	"FillStronger":  true,
	"Hover":         true,
	"Active":        true,
	"Hairline":      true,
	"Border":        true,
	"Raised":        true,
	"Text":          true,
	"TextSecondary": true,
	"TextMuted":     true,
	"TextSubtle":    true,
	"TextFaint":     true,
	"Accent":        true,
	"AccentHover":   true,
	"AccentPressed": true,
	"OnAccent":      true,
	"Focus":         true,
	"Selection":     true,
	"Danger":        true,
	"Warning":       true,
	"Success":       true,
	"Info":          true,
	"Shadow":        true,
	"OnIdentity":    true,
	"Inset":         true,
	"Knob":          true,
}

func isStaticRoleStyleFunc(fn *ast.FuncLit) bool {
	if fn.Body == nil || len(fn.Body.List) == 0 || len(fn.Body.List) > 2 {
		return false
	}
	rolesVar := ""
	idx := 0
	if len(fn.Body.List) == 2 {
		assign, ok := fn.Body.List[0].(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return false
		}
		id, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || !isRolesCall(assign.Rhs[0]) {
			return false
		}
		rolesVar = id.Name
		idx = 1
	}
	ret, ok := fn.Body.List[idx].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	cl, ok := ret.Results[0].(*ast.CompositeLit)
	if !ok || !isCoreStyleType(cl.Type) {
		return false
	}
	usedRole := false
	okExpr := true
	var checkExpr func(ast.Expr)
	checkExpr = func(e ast.Expr) {
		if !okExpr || e == nil {
			return
		}
		switch x := e.(type) {
		case *ast.BasicLit:
		case *ast.Ident:
			// Allow constants / nil / booleans; reject dynamic local vars except rolesVar.
			if x.Name == "true" || x.Name == "false" || x.Name == "nil" {
				return
			}
			// Package-level or constant identifiers (e.g. avatarSize) are static,
			// but local signals/vars cannot be distinguished without go/types.
			// Keep check conservative: only allow known static helpers or literals.
			okExpr = false
		case *ast.UnaryExpr:
			checkExpr(x.X)
		case *ast.BinaryExpr:
			checkExpr(x.X)
			checkExpr(x.Y)
		case *ast.ParenExpr:
			checkExpr(x.X)
		case *ast.CompositeLit:
			if !isStaticCompositeType(x.Type) {
				okExpr = false
				return
			}
			for _, elt := range x.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					checkExpr(kv.Value)
				} else {
					checkExpr(elt)
				}
			}
		case *ast.SelectorExpr:
			if rolesVar != "" {
				if id, ok := x.X.(*ast.Ident); ok && id.Name == rolesVar {
					if !bridgedThemeRoles[x.Sel.Name] {
						okExpr = false
						return
					}
					usedRole = true
					return
				}
			}
			if isRolesCall(x.X) {
				if !bridgedThemeRoles[x.Sel.Name] {
					okExpr = false
					return
				}
				usedRole = true
				return
			}
			if id, ok := x.X.(*ast.Ident); ok && (id.Name == "core" || id.Name == "theme") {
				return
			}
			okExpr = false
		case *ast.CallExpr:
			if isStaticStyleHelper(x.Fun) {
				for _, arg := range x.Args {
					checkExpr(arg)
				}
				return
			}
			okExpr = false
		default:
			okExpr = false
		}
	}
	checkExpr(cl)
	return okExpr && usedRole
}

func isRolesCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	if id, ok := call.Fun.(*ast.Ident); ok {
		return id.Name == "uiRoles" && len(call.Args) == 1
	}
	_, ok = isSelectorCall(call, "roles")
	return ok && len(call.Args) == 0
}

func isCoreStyleType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Style" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "core"
}

func isStaticCompositeType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "core" && (sel.Sel.Name == "Style" || sel.Sel.Name == "Edges" || sel.Sel.Name == "EnvEdges" || sel.Sel.Name == "Transition")
}

func isStaticStyleHelper(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		switch f.Name {
		case "uiPt", "edgesXY", "edgesAll":
			return true
		}
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok && id.Name == "core" {
			switch f.Sel.Name {
			case "Pt", "Pct", "Alpha", "Shrink", "All", "Symmetric", "Points":
				return true
			}
		}
	}
	return false
}

// TestUINoPureThemeRoleStyleFunc prevents pure theme-role StyleFunc closures
// from creeping back into internal/ui; use static Style with theme.Color* instead.
func TestUINoPureThemeRoleStyleFunc(t *testing.T) {
	fset, files := parseProductionUIFiles(t)
	var hits []string
	for _, pf := range files {
		ast.Inspect(pf.file, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok {
				return true
			}
			id, ok := kv.Key.(*ast.Ident)
			if !ok || id.Name != "StyleFunc" {
				return true
			}
			fn, ok := kv.Value.(*ast.FuncLit)
			if !ok {
				return true
			}
			if isStaticRoleStyleFunc(fn) {
				pos := fset.Position(kv.Pos())
				hits = append(hits, fmt.Sprintf("%s:%d", pf.name, pos.Line))
			}
			return true
		})
	}
	if len(hits) > 0 {
		t.Errorf("found %d pure theme-role StyleFunc closure(s); replace with static Style + theme.Color*:\n  %s", len(hits), strings.Join(hits, "\n  "))
	}
}
