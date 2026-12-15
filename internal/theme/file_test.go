// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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
		"unknown top key":    schemeFile("Harbor", nil, &mocha) + "extra: 1\n",
		"unknown role":       "name: Harbor\ndark:\n  inherit: catppuccin-mocha\n  roles:\n    not_a_role: \"#112233\"\n",
		"unknown inherit":    "name: Harbor\nvariants:\n  - dark: true\n    inherit: no-such-scheme\n",
		"duplicate variant":  "name: Harbor\nvariants:\n  - flavor: Night\n    dark: true\n    inherit: catppuccin-mocha\n  - flavor: Night\n    dark: true\n    inherit: catppuccin-mocha\n",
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

func TestParseFileMultiVariantPatchAndOverrides(t *testing.T) {
	yamlData := `
name: Catppuccin
variants:
  - flavor: Mocha
    dark: true
    colors:
      blue: "#ff5500"
    soft:
      base: "#242438"
      mantle: "#1d1d2d"
      crust: "#161624"
    roles:
      card: "#1e1f30"
      hover: "#cdd6f420"
  - flavor: Espresso
    dark: true
    inherit: catppuccin-mocha
    colors:
      base: "#12121a"
`
	vs, err := ParseFile([]byte(yamlData))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 {
		t.Fatalf("parsed %d variants, want 2", len(vs))
	}
	mocha := vs[0]
	if mocha.ID != "catppuccin-mocha" || mocha.Family != "Catppuccin" || mocha.Flavor != "Mocha" {
		t.Fatalf("mocha metadata = %+v", mocha)
	}
	if mocha.Ramp[Blue] != core.RGB(0xff5500) || mocha.Ramp[Base] != Builtin.Lookup("catppuccin-mocha", true).Ramp[Base] {
		t.Fatalf("mocha patch did not preserve base slots")
	}
	if !slices.Equal(mocha.Soft, []core.Color{core.RGB(0x242438), core.RGB(0x1d1d2d), core.RGB(0x161624)}) {
		t.Fatalf("mocha.Soft = %+v", mocha.Soft)
	}
	if c, ok := mocha.Overrides.Get(RoleCard); !ok || c != core.RGB(0x1e1f30) {
		t.Fatalf("mocha card override = (%#08x, %v)", uint32(c), ok)
	}
	if c, ok := mocha.Overrides.Get(RoleHover); !ok || c != core.Color(0xcdd6f420) {
		t.Fatalf("mocha hover override = (%#08x, %v)", uint32(c), ok)
	}

	espresso := vs[1]
	if espresso.ID != "custom-catppuccin-espresso-dark" || espresso.Flavor != "Espresso" || espresso.Ramp[Base] != core.RGB(0x12121a) {
		t.Fatalf("espresso = %+v", espresso)
	}

	// Round-trip through FormatVariants preserves all flavors, tails, and role overrides.
	formatted, err := FormatVariants(vs)
	if err != nil {
		t.Fatal(err)
	}
	reparsed, err := ParseFile(formatted)
	if err != nil {
		t.Fatalf("reparse failed: %v\n%s", err, formatted)
	}
	if len(reparsed) != 2 || reparsed[0].ID != "catppuccin-mocha" || !slices.Equal(reparsed[0].Soft, mocha.Soft) || reparsed[0].Overrides != mocha.Overrides {
		t.Fatalf("round-trip mismatch: %+v", reparsed)
	}
	if reparsed[1].ID != "custom-catppuccin-espresso-dark" || reparsed[1].Ramp[Base] != core.RGB(0x12121a) {
		t.Fatalf("round-trip espresso mismatch: %+v", reparsed[1])
	}
}

func TestFormatVariantsFullBuiltinFamilyRoundTrip(t *testing.T) {
	var catppuccin []Variant
	for _, v := range Builtin.Variants {
		if v.Family == "Catppuccin" {
			catppuccin = append(catppuccin, v)
		}
	}
	data, err := FormatVariants(catppuccin)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != len(catppuccin) {
		t.Fatalf("parsed %d variants, want %d", len(parsed), len(catppuccin))
	}
	for i := range catppuccin {
		if parsed[i].ID != catppuccin[i].ID || parsed[i].Ramp != catppuccin[i].Ramp || parsed[i].Flavor != catppuccin[i].Flavor {
			t.Fatalf("variant %d mismatch: got %+v, want %+v", i, parsed[i].ID, catppuccin[i].ID)
		}
	}

	// Gruvbox keeps its official Soft and Hard tails through FormatVariants -> ParseFile.
	var gruvbox []Variant
	for _, v := range Builtin.Variants {
		if v.Family == "Gruvbox" {
			gruvbox = append(gruvbox, v)
		}
	}
	gData, err := FormatVariants(gruvbox)
	if err != nil {
		t.Fatal(err)
	}
	gParsed, err := ParseFile(gData)
	if err != nil {
		t.Fatal(err)
	}
	for i := range gruvbox {
		if !slices.Equal(gParsed[i].Soft, gruvbox[i].Soft) || !slices.Equal(gParsed[i].Hard, gruvbox[i].Hard) {
			t.Fatalf("gruvbox %d soft/hard mismatch", i)
		}
	}
}
