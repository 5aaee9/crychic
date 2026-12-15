// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// schemeFile writes a scheme file named name from the given ramps, nil for
// an appearance it leaves out.
func schemeFile(name string, light, dark *Ramp) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\n", name)
	for _, part := range []struct {
		key  string
		ramp *Ramp
	}{{"light", light}, {"dark", dark}} {
		if part.ramp == nil {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", part.key)
		for s, slot := range slotNames {
			fmt.Fprintf(&b, "  %s: \"#%06x\"\n", slot, uint32(part.ramp[s])>>8)
		}
	}
	return b.String()
}

func TestParseFile(t *testing.T) {
	latte, mocha := Builtin.Lookup("catppuccin-latte", false).Ramp, Builtin.Lookup("catppuccin-mocha", true).Ramp
	vs, err := ParseFile([]byte(schemeFile("Harbor Night", &latte, &mocha)))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].ID != "custom-harbor-night-dark" || !vs[0].Dark || vs[0].Ramp != mocha || vs[1].Ramp != latte || vs[1].Family != "Harbor Night" || !vs[1].Custom {
		t.Fatalf("parsed %+v", vs)
	}
	if vs, err := ParseFile([]byte(schemeFile("Dusk", nil, &mocha))); err != nil || len(vs) != 1 {
		t.Fatalf("a dark-only file gave %d variants, %v", len(vs), err)
	}

	missing := strings.Replace(schemeFile("Harbor", nil, &mocha), "  crust:", "  crumb:", 1)
	for name, data := range map[string]string{
		"not YAML":           "name: [",
		"no palette":         "name: Harbor\n",
		"no name":            schemeFile("", nil, &mocha),
		"built-in family":    schemeFile("Nord", nil, &mocha),
		"built-in variant":   schemeFile("Graphite Light", &latte, nil),
		"built-in slug":      schemeFile("catppuccin-mocha", nil, &mocha),
		"missing slot":       missing,
		"bad color":          strings.Replace(schemeFile("Harbor", nil, &mocha), "\"#1e1e2e\"", "\"#1e1e2\"", 1),
		"light base as dark": schemeFile("Harbor", nil, &latte),
		"control char name":  schemeFile("Harbor\nEvil", nil, &mocha),
		"too long name":      schemeFile(strings.Repeat("a", maxSchemeNameRunes+1), nil, &mocha),
		"multi doc":          schemeFile("Harbor", nil, &mocha) + "---\nname: Second\n",
	} {
		if _, err := ParseFile([]byte(data)); !errors.Is(err, ErrNotSchemeFile) {
			t.Errorf("%s: err = %v, want ErrNotSchemeFile", name, err)
		}
	}
	aliasYAML := strings.Replace(schemeFile("Harbor", nil, &mocha), "  rosewater: \"#f5e0dc\"", "  rosewater: &rw \"#f5e0dc\"", 1)
	aliasYAML = strings.Replace(aliasYAML, "  flamingo: \"#f2cdcd\"", "  flamingo: *rw", 1)
	if _, err := ParseFile([]byte(aliasYAML)); !errors.Is(err, ErrNotSchemeFile) {
		t.Errorf("yaml alias ref: err = %v, want ErrNotSchemeFile", err)
	}
}

func TestHasReadableContrast(t *testing.T) {
	mocha := Builtin.Lookup("catppuccin-mocha", true)
	if !HasReadableContrast(mocha) {
		t.Fatal("Catppuccin Mocha must pass readable contrast")
	}
	unreadable := mocha
	unreadable.Ramp[Text] = unreadable.Ramp[Base]
	if HasReadableContrast(unreadable) {
		t.Fatal("identical text and base must fail readable contrast")
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"Rosé Pine Moon": "rosé-pine-moon", "  Harbor--Night 2 ": "harbor-night-2", "港湾 夜": "港湾-夜", "!!!": ""} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatFileRoundTrip(t *testing.T) {
	latte, mocha := Builtin.Lookup("catppuccin-latte", false).Ramp, Builtin.Lookup("catppuccin-mocha", true).Ramp
	data, err := FormatFile("Harbor: Night", &latte, &mocha)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := ParseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].Family != "Harbor: Night" || vs[0].Ramp != mocha || vs[1].Ramp != latte {
		t.Fatalf("round-trip variants = %+v", vs)
	}
	if _, err := FormatFile("Harbor", nil, nil); !errors.Is(err, ErrNotSchemeFile) {
		t.Fatalf("empty palettes err = %v, want ErrNotSchemeFile", err)
	}
}

func TestLoadDirCanonicalAndLegacy(t *testing.T) {
	dir := t.TempDir()
	latte, mocha := Builtin.Lookup("catppuccin-latte", false).Ramp, Builtin.Lookup("catppuccin-mocha", true).Ramp
	canonical, err := FormatFile("Harbor", nil, &mocha)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := FormatFile("Harbor", &latte, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := FormatFile("LegacyOnly", &latte, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "harbor"+SchemeFileExt), canonical, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "harbor.yaml"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy-only.yml"), other, 0o600); err != nil {
		t.Fatal(err)
	}
	vs, errs := LoadDir(dir)
	if len(errs) != 0 {
		t.Fatalf("LoadDir errs = %v", errs)
	}
	if len(vs) != 3 {
		t.Fatalf("loaded %d variants, want 3", len(vs))
	}
	reg := Registry{Variants: vs}
	if got := reg.Lookup("custom-harbor-dark", true); got.Ramp != mocha {
		t.Fatalf("dark Harbor = %+v", got.ID)
	}
	if got := reg.Lookup("custom-harbor-light", false); got.Ramp != latte {
		t.Fatalf("light Harbor = %+v", got.ID)
	}
	if got := reg.Lookup("custom-legacyonly-light", false); got.Family != "LegacyOnly" {
		t.Fatalf("legacy .yml = %+v", got.ID)
	}
}
