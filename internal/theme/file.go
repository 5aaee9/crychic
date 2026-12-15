// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// slotNames name the slots in a scheme file, in Slot order.
var slotNames = [slotCount]string{
	"rosewater", "flamingo", "pink", "mauve", "red", "maroon", "peach", "yellow",
	"green", "teal", "sky", "sapphire", "blue", "lavender", "text", "subtext1",
	"subtext0", "overlay2", "overlay1", "overlay0", "surface2", "surface1",
	"surface0", "base", "mantle", "crust",
}

// SchemeFileExt is the canonical file extension for Crychic color schemes.
const SchemeFileExt = ".crychic_theme.yaml"

const maxSchemeNameRunes = 64

// ErrNotSchemeFile reports a file that is not a color scheme file.
var ErrNotSchemeFile = errors.New("not a color scheme file")

func decodeSchemeYAML(data []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected second YAML document")
	}
	if err := rejectYAMLAliases(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func rejectYAMLAliases(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		return errors.New("YAML aliases are not allowed")
	}
	for _, child := range n.Content {
		if err := rejectYAMLAliases(child); err != nil {
			return err
		}
	}
	return nil
}

func validSchemeName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > maxSchemeNameRunes {
		return false
	}
	return !strings.ContainsFunc(name, unicode.IsControl)
}

func mappingEntries(n *yaml.Node) ([]*yaml.Node, error) {
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return nil, errors.New("expected a YAML mapping")
	}
	return n.Content, nil
}

func checkKnownKeys(n *yaml.Node, allowed ...string) error {
	entries, err := mappingEntries(n)
	if err != nil {
		return err
	}
	for i := 0; i < len(entries); i += 2 {
		key := entries[i].Value
		if !slices.Contains(allowed, key) {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

type variantSpec struct {
	flavor  string
	dark    *bool
	inherit string
	colors  map[string]string
	soft    map[string]string
	hard    map[string]string
	roles   map[string]string
}

func parseVariantBlock(n *yaml.Node, dark bool) (variantSpec, error) {
	entries, err := mappingEntries(n)
	if err != nil {
		return variantSpec{}, err
	}
	d := dark
	spec := variantSpec{dark: &d}
	var rawColors map[string]string
	inline := make(map[string]string)

	for i := 0; i < len(entries); i += 2 {
		key, val := entries[i].Value, entries[i+1]
		switch key {
		case "flavor":
			if err := val.Decode(&spec.flavor); err != nil {
				return variantSpec{}, err
			}
		case "inherit":
			if err := val.Decode(&spec.inherit); err != nil {
				return variantSpec{}, err
			}
		case "colors":
			if err := val.Decode(&rawColors); err != nil {
				return variantSpec{}, err
			}
		case "soft":
			if err := val.Decode(&spec.soft); err != nil {
				return variantSpec{}, err
			}
		case "hard":
			if err := val.Decode(&spec.hard); err != nil {
				return variantSpec{}, err
			}
		case "roles":
			if err := val.Decode(&spec.roles); err != nil {
				return variantSpec{}, err
			}
		default:
			if _, ok := slotIndex(key); !ok {
				return variantSpec{}, fmt.Errorf("unknown slot %q", key)
			}
			var hex string
			if err := val.Decode(&hex); err != nil {
				return variantSpec{}, err
			}
			inline[key] = hex
		}
	}
	if rawColors != nil && len(inline) > 0 {
		return variantSpec{}, errors.New("cannot mix colors and inline slots")
	}
	if rawColors != nil {
		spec.colors = rawColors
	} else if len(inline) > 0 {
		spec.colors = inline
	}
	return spec, nil
}

func parseVariantListItem(n *yaml.Node) (variantSpec, error) {
	if err := checkKnownKeys(n, "flavor", "dark", "inherit", "colors", "soft", "hard", "roles"); err != nil {
		return variantSpec{}, err
	}
	var raw struct {
		Flavor  string            `yaml:"flavor"`
		Dark    *bool             `yaml:"dark"`
		Inherit string            `yaml:"inherit"`
		Colors  map[string]string `yaml:"colors"`
		Soft    map[string]string `yaml:"soft"`
		Hard    map[string]string `yaml:"hard"`
		Roles   map[string]string `yaml:"roles"`
	}
	if err := n.Decode(&raw); err != nil {
		return variantSpec{}, err
	}
	return variantSpec{
		flavor:  raw.Flavor,
		dark:    raw.Dark,
		inherit: raw.Inherit,
		colors:  raw.Colors,
		soft:    raw.Soft,
		hard:    raw.Hard,
		roles:   raw.Roles,
	}, nil
}

// ParseFile reads a color scheme file: YAML with a name and light/dark
// palettes or a variants list, supporting optional flavor, inherit, soft/hard
// contrast tails, role overrides, and partial slot patches.
func ParseFile(data []byte) ([]Variant, error) {
	doc, err := decodeSchemeYAML(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
	}
	if err := checkKnownKeys(doc, "name", "inherit", "light", "dark", "variants"); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
	}
	var f struct {
		Name     string      `yaml:"name"`
		Inherit  string      `yaml:"inherit"`
		Light    yaml.Node   `yaml:"light"`
		Dark     yaml.Node   `yaml:"dark"`
		Variants []yaml.Node `yaml:"variants"`
	}
	if err := doc.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
	}
	name := strings.TrimSpace(f.Name)
	slug := Slug(name)
	hasLight := f.Light.Kind != 0
	hasDark := f.Dark.Kind != 0
	if !validSchemeName(name) || slug == "" || (!hasLight && !hasDark && len(f.Variants) == 0) {
		return nil, fmt.Errorf("%w: it needs a name and at least one palette or variant", ErrNotSchemeFile)
	}

	var specs []variantSpec
	for _, part := range []struct {
		dark    bool
		present bool
		node    *yaml.Node
	}{{true, hasDark, &f.Dark}, {false, hasLight, &f.Light}} {
		if !part.present {
			continue
		}
		spec, err := parseVariantBlock(part.node, part.dark)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
		}
		specs = append(specs, spec)
	}
	for i := range f.Variants {
		spec, err := parseVariantListItem(&f.Variants[i])
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
		}
		specs = append(specs, spec)
	}

	out := make([]Variant, 0, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		v, err := resolveVariantSpec(name, f.Inherit, spec, out)
		if err != nil {
			return nil, err
		}
		if seen[v.ID] {
			return nil, fmt.Errorf("%w: duplicate variant %q", ErrNotSchemeFile, v.ID)
		}
		seen[v.ID] = true
		out = append(out, v)
	}
	return out, nil
}

func resolveVariantSpec(family, defaultInherit string, spec variantSpec, parsed []Variant) (Variant, error) {
	flavor := strings.TrimSpace(spec.flavor)
	if flavor != "" && (!validSchemeName(flavor) || Slug(flavor) == "") {
		return Variant{}, fmt.Errorf("%w: invalid flavor %q", ErrNotSchemeFile, spec.flavor)
	}
	inheritRef := strings.TrimSpace(spec.inherit)
	if inheritRef == "" {
		inheritRef = strings.TrimSpace(defaultInherit)
	}

	var dark bool
	var base Variant
	var hasBase bool

	if inheritRef != "" {
		base, hasBase = findInheritBase(inheritRef, flavor, spec.dark, parsed)
		if !hasBase {
			return Variant{}, fmt.Errorf("%w: unknown inherit base %q", ErrNotSchemeFile, inheritRef)
		}
		if spec.dark != nil {
			dark = *spec.dark
		} else {
			dark = base.Dark
		}
	} else {
		if spec.dark == nil {
			return Variant{}, fmt.Errorf("%w: variant %q must specify dark", ErrNotSchemeFile, flavor)
		}
		dark = *spec.dark
	}

	hasFullRamp := len(spec.colors) == len(slotNames)
	if !hasBase && !hasFullRamp {
		probe := Variant{Name: family, Family: family, Flavor: flavor, Dark: dark}
		if b, ok := (Registry{Variants: parsed}).MatchVariant(probe); ok {
			base, hasBase = b, true
		} else if b, ok := Builtin.MatchVariant(probe); ok {
			base, hasBase = b, true
		}
	}

	var ramp Ramp
	var err error
	if hasBase {
		ramp = base.Ramp
		if len(spec.colors) > 0 {
			ramp, err = patchRamp(ramp, spec.colors)
			if err != nil {
				return Variant{}, err
			}
		}
	} else {
		ramp, err = parseRamp(spec.colors)
		if err != nil {
			return Variant{}, err
		}
	}
	if ramp[Base].Dark() != dark {
		return Variant{}, fmt.Errorf("%w: the %s palette's base is not %s", ErrNotSchemeFile, appearanceName(dark), appearanceName(dark))
	}

	var soft, hard []core.Color
	var overrides RoleOverrides
	if hasBase && (!hasFullRamp || inheritRef != "") {
		soft = slices.Clone(base.Soft)
		hard = slices.Clone(base.Hard)
		overrides = base.Overrides
	}
	if spec.soft != nil {
		soft, err = parseTail(spec.soft, ramp, soft)
		if err != nil {
			return Variant{}, err
		}
	}
	if spec.hard != nil {
		hard, err = parseTail(spec.hard, ramp, hard)
		if err != nil {
			return Variant{}, err
		}
	}
	if spec.roles != nil {
		if err := parseRoles(&overrides, spec.roles); err != nil {
			return Variant{}, err
		}
	}

	v := Variant{
		Name:      family,
		Family:    family,
		Flavor:    flavor,
		Dark:      dark,
		Ramp:      ramp,
		Soft:      soft,
		Hard:      hard,
		Overrides: overrides,
		Custom:    true,
	}
	if matched, ok := Builtin.MatchVariant(v); ok {
		v.ID = matched.ID
		v.Family = matched.Family
		v.Name = matched.Name
		if v.Flavor == "" {
			v.Flavor = matched.Flavor
		}
	} else {
		v.ID = customVariantID(family, flavor, dark)
		if canonical := canonicalFamilyName(family); canonical != "" {
			v.Family = canonical
		}
		if flavor != "" && !strings.EqualFold(v.Family, flavor) {
			v.Name = v.Family + " " + flavor
		} else {
			v.Name = v.Family
		}
	}
	return v, nil
}

func canonicalFamilyName(family string) string {
	for _, v := range Builtin.Variants {
		if sameSchemeName(v.Family, family) {
			return v.Family
		}
	}
	return ""
}

func customVariantID(family, flavor string, dark bool) string {
	parts := []string{"custom", Slug(family)}
	if s := Slug(flavor); s != "" {
		parts = append(parts, s)
	}
	parts = append(parts, appearanceName(dark))
	return strings.Join(parts, "-")
}

func findInheritBase(ref, flavor string, darkOpt *bool, parsed []Variant) (Variant, bool) {
	search := func(reg Registry) (Variant, bool) {
		for _, v := range reg.Variants {
			if v.ID == ref && (darkOpt == nil || v.Dark == *darkOpt) {
				return v, true
			}
		}
		if darkOpt != nil {
			if v, ok := reg.MatchVariant(Variant{Name: ref, Family: ref, Flavor: flavor, Dark: *darkOpt}); ok {
				return v, true
			}
		} else {
			var found *Variant
			for i := range reg.Variants {
				v := &reg.Variants[i]
				if sameSchemeName(v.Name, ref) || (sameSchemeName(v.Family, ref) && (flavor == "" || sameSchemeName(v.Flavor, flavor))) {
					if found != nil {
						return Variant{}, false
					}
					found = v
				}
			}
			if found != nil {
				return *found, true
			}
		}
		return Variant{}, false
	}
	if v, ok := search(Registry{Variants: parsed}); ok {
		return v, true
	}
	return search(Builtin)
}

func appearanceName(dark bool) string {
	if dark {
		return "dark"
	}
	return "light"
}

func slotIndex(name string) (Slot, bool) {
	for s, sn := range slotNames {
		if sn == name {
			return Slot(s), true
		}
	}
	return 0, false
}

func parseHexColor(raw string, allowAlpha bool) (core.Color, error) {
	trimmed := strings.TrimSpace(raw)
	hex, found := strings.CutPrefix(trimmed, "#")
	if !found || (len(hex) != 6 && (!allowAlpha || len(hex) != 8)) {
		return 0, errors.New("bad hex length")
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, err
	}
	if len(hex) == 6 {
		return core.RGB(uint32(v)), nil
	}
	return core.Color(uint32(v)), nil
}

func parseRamp(slots map[string]string) (Ramp, error) {
	var r Ramp
	for s, name := range slotNames {
		v, ok := slots[name]
		if !ok {
			return r, fmt.Errorf("%w: %s is missing", ErrNotSchemeFile, name)
		}
		c, err := parseHexColor(v, false)
		if err != nil {
			return r, fmt.Errorf("%w: %s is %q, not #rrggbb", ErrNotSchemeFile, name, v)
		}
		r[s] = c
	}
	if len(slots) != len(slotNames) {
		return r, fmt.Errorf("%w: it names slots besides the %d known ones", ErrNotSchemeFile, len(slotNames))
	}
	return r, nil
}

func patchRamp(r Ramp, slots map[string]string) (Ramp, error) {
	for name, raw := range slots {
		s, ok := slotIndex(name)
		if !ok {
			return r, fmt.Errorf("%w: unknown slot %q", ErrNotSchemeFile, name)
		}
		c, err := parseHexColor(raw, false)
		if err != nil {
			return r, fmt.Errorf("%w: %s is %q, not #rrggbb", ErrNotSchemeFile, name, raw)
		}
		r[s] = c
	}
	return r, nil
}

func parseTail(slots map[string]string, ramp Ramp, baseTail []core.Color) ([]core.Color, error) {
	if len(slots) == 0 {
		return nil, fmt.Errorf("%w: empty contrast tail", ErrNotSchemeFile)
	}
	minSlot := slotCount
	parsed := make(map[Slot]core.Color, len(slots))
	for name, raw := range slots {
		s, ok := slotIndex(name)
		if !ok {
			return nil, fmt.Errorf("%w: unknown tail slot %q", ErrNotSchemeFile, name)
		}
		c, err := parseHexColor(raw, false)
		if err != nil {
			return nil, fmt.Errorf("%w: %s is %q, not #rrggbb", ErrNotSchemeFile, name, raw)
		}
		parsed[s] = c
		if s < minSlot {
			minSlot = s
		}
	}
	if len(baseTail) > 0 && slotCount-Slot(len(baseTail)) < minSlot {
		minSlot = slotCount - Slot(len(baseTail))
	}
	tail := make([]core.Color, slotCount-minSlot)
	for s := minSlot; s < slotCount; s++ {
		if c, ok := parsed[s]; ok {
			tail[s-minSlot] = c
		} else if baseOff := int(s) - (int(slotCount) - len(baseTail)); baseOff >= 0 && baseOff < len(baseTail) {
			tail[s-minSlot] = baseTail[baseOff]
		} else {
			tail[s-minSlot] = ramp[s]
		}
	}
	return tail, nil
}

func parseRoles(dst *RoleOverrides, roles map[string]string) error {
	for name, raw := range roles {
		slot, ok := RoleSlotByName(name)
		if !ok {
			return fmt.Errorf("%w: unknown role %q", ErrNotSchemeFile, name)
		}
		c, err := parseHexColor(raw, true)
		if err != nil {
			return fmt.Errorf("%w: role %s is %q, not #rrggbb or #rrggbbaa", ErrNotSchemeFile, name, raw)
		}
		dst.Set(slot, c)
	}
	return nil
}

// Slug is name as a file and ID part: lower-case letters and digits joined
// by single hyphens.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(name) {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(c)
			dash = false
		default:
			dash = true
		}
	}
	return b.String()
}

// HasReadableContrast reports whether v's text meets MinTextContrast on its base.
func HasReadableContrast(v Variant) bool {
	return Contrast(v.Ramp[Text], v.Ramp[Base]) >= MinTextContrast
}

func isSimpleVariantSet(vs []Variant) bool {
	if len(vs) == 0 || len(vs) > 2 {
		return false
	}
	var seenLight, seenDark bool
	for _, v := range vs {
		if v.Flavor != "" || len(v.Soft) > 0 || len(v.Hard) > 0 || v.Overrides.Any() {
			return false
		}
		if v.Dark {
			if seenDark {
				return false
			}
			seenDark = true
		} else {
			if seenLight {
				return false
			}
			seenLight = true
		}
	}
	return true
}

func formatColorHex(c core.Color) string {
	u := uint32(c)
	if u&0xff == 0xff {
		return fmt.Sprintf("#%06x", u>>8)
	}
	return fmt.Sprintf("#%08x", u)
}

func writeTailYAML(b *strings.Builder, key string, tail []core.Color) {
	if len(tail) == 0 {
		return
	}
	fmt.Fprintf(b, "    %s:\n", key)
	start := slotCount - Slot(len(tail))
	for i, c := range tail {
		fmt.Fprintf(b, "      %s: %q\n", slotNames[start+Slot(i)], formatColorHex(c))
	}
}

// FormatVariants encodes parsed variants back into canonical scheme YAML.
func FormatVariants(vs []Variant) ([]byte, error) {
	if len(vs) == 0 {
		return nil, fmt.Errorf("%w: it needs a name and a light or dark palette", ErrNotSchemeFile)
	}
	if isSimpleVariantSet(vs) {
		var light, dark *Ramp
		for i := range vs {
			r := vs[i].Ramp
			if vs[i].Dark {
				dark = &r
			} else {
				light = &r
			}
		}
		return FormatFile(vs[0].Family, light, dark)
	}
	name := strings.TrimSpace(vs[0].Family)
	if Slug(name) == "" {
		return nil, fmt.Errorf("%w: it needs a name and at least one palette or variant", ErrNotSchemeFile)
	}
	quotedName, err := yaml.Marshal(name)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("name: ")
	b.Write(quotedName)
	b.WriteString("variants:\n")
	for _, v := range vs {
		if v.Flavor != "" {
			quotedFlavor, err := yaml.Marshal(v.Flavor)
			if err != nil {
				return nil, err
			}
			b.WriteString("  - flavor: ")
			b.Write(quotedFlavor)
			fmt.Fprintf(&b, "    dark: %t\n", v.Dark)
		} else {
			fmt.Fprintf(&b, "  - dark: %t\n", v.Dark)
		}
		b.WriteString("    colors:\n")
		for s, slot := range slotNames {
			fmt.Fprintf(&b, "      %s: \"#%06x\"\n", slot, uint32(v.Ramp[s])>>8)
		}
		writeTailYAML(&b, "soft", v.Soft)
		writeTailYAML(&b, "hard", v.Hard)
		if v.Overrides.Any() {
			b.WriteString("    roles:\n")
			for s := RoleSlot(0); s < roleSlotCount; s++ {
				if c, ok := v.Overrides.Get(s); ok {
					fmt.Fprintf(&b, "      %s: %q\n", RoleSlotName(s), formatColorHex(c))
				}
			}
		}
	}
	return []byte(b.String()), nil
}

func FormatFile(name string, light, dark *Ramp) ([]byte, error) {
	name = strings.TrimSpace(name)
	if Slug(name) == "" || (light == nil && dark == nil) {
		return nil, fmt.Errorf("%w: it needs a name and a light or dark palette", ErrNotSchemeFile)
	}
	quotedName, err := yaml.Marshal(name)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("name: ")
	b.Write(quotedName)
	for _, part := range []struct {
		key  string
		ramp *Ramp
	}{{"dark", dark}, {"light", light}} {
		if part.ramp == nil {
			continue
		}
		fmt.Fprintf(&b, "%s:\n", part.key)
		for s, slot := range slotNames {
			fmt.Fprintf(&b, "  %s: \"#%06x\"\n", slot, uint32(part.ramp[s])>>8)
		}
	}
	return []byte(b.String()), nil
}

func schemeFileRank(name string) int {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, SchemeFileExt):
		return 0
	case strings.HasSuffix(lower, ".yaml"):
		return 1
	case strings.HasSuffix(lower, ".yml"):
		return 2
	default:
		return -1
	}
}

// LoadDir reads the scheme files in dir, preferring .crychic_theme.yaml over
// legacy .yaml/.yml files, skipping those that do not parse and reporting why.
func LoadDir(dir string) ([]Variant, []error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	type candidate struct {
		path string
		rank int
	}
	var candidates []candidate
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if rank := schemeFileRank(e.Name()); rank >= 0 {
			candidates = append(candidates, candidate{path: filepath.Join(dir, e.Name()), rank: rank})
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return strings.Compare(a.path, b.path)
	})
	var out []Variant
	var errs []error
	seen := make(map[string]bool)
	for _, c := range candidates {
		data, err := os.ReadFile(c.path)
		if err == nil {
			var vs []Variant
			if vs, err = ParseFile(data); err == nil {
				for _, v := range vs {
					if !seen[v.ID] {
						seen[v.ID] = true
						out = append(out, v)
					}
				}
				continue
			}
		}
		errs = append(errs, fmt.Errorf("%s: %w", c.path, err))
	}
	return out, errs
}
