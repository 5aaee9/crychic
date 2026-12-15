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

// ParseFile reads a color scheme file: YAML with a name and, for light,
// dark or both, every slot of a ramp by its Catppuccin name as #rrggbb.
//
//	name: Harbor
//	dark:
//	  rosewater: "#f5e0dc"
//	  # … every slot …
//	  crust: "#11111b"
//
// The blue slot is the scheme's accent.
func decodeSchemeYAML(data []byte, dst any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected second YAML document")
	}
	if err := rejectYAMLAliases(&doc); err != nil {
		return err
	}
	return doc.Decode(dst)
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

func ParseFile(data []byte) ([]Variant, error) {
	var f struct {
		Name  string            `yaml:"name"`
		Light map[string]string `yaml:"light"`
		Dark  map[string]string `yaml:"dark"`
	}
	if err := decodeSchemeYAML(data, &f); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
	}
	name := strings.TrimSpace(f.Name)
	slug := Slug(name)
	if !validSchemeName(name) || slug == "" || (f.Light == nil && f.Dark == nil) {
		return nil, fmt.Errorf("%w: it needs a name and a light or dark palette", ErrNotSchemeFile)
	}
	if Builtin.hasBuiltinName(name) {
		return nil, fmt.Errorf("%w: %q names a built-in scheme", ErrNotSchemeFile, name)
	}
	out := make([]Variant, 0, 2)
	for _, part := range []struct {
		dark  bool
		slots map[string]string
	}{{true, f.Dark}, {false, f.Light}} {
		if part.slots == nil {
			continue
		}
		ramp, err := parseRamp(part.slots)
		if err != nil {
			return nil, err
		}
		id := "custom-" + slug + "-light"
		if part.dark {
			id = "custom-" + slug + "-dark"
		}
		if ramp[Base].Dark() != part.dark {
			return nil, fmt.Errorf("%w: the %s palette's base is not %s", ErrNotSchemeFile, appearanceName(part.dark), appearanceName(part.dark))
		}
		out = append(out, Variant{ID: id, Name: name, Family: name, Dark: part.dark, Ramp: ramp, Custom: true})
	}
	return out, nil
}

func appearanceName(dark bool) string {
	if dark {
		return "dark"
	}
	return "light"
}

func parseRamp(slots map[string]string) (Ramp, error) {
	var r Ramp
	for s, name := range slotNames {
		v, ok := slots[name]
		if !ok {
			return r, fmt.Errorf("%w: %s is missing", ErrNotSchemeFile, name)
		}
		hex, found := strings.CutPrefix(strings.TrimSpace(v), "#")
		rgb, err := strconv.ParseUint(hex, 16, 32)
		if !found || len(hex) != 6 || err != nil {
			return r, fmt.Errorf("%w: %s is %q, not #rrggbb", ErrNotSchemeFile, name, v)
		}
		r[s] = core.RGB(uint32(rgb))
	}
	if len(slots) != len(slotNames) {
		return r, fmt.Errorf("%w: it names slots besides the %d known ones", ErrNotSchemeFile, len(slotNames))
	}
	return r, nil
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

func (r Registry) hasBuiltinName(name string) bool {
	slug := Slug(name)
	for _, v := range r.Variants {
		if strings.EqualFold(v.Family, name) || strings.EqualFold(v.Name, name) ||
			(slug != "" && (Slug(v.Family) == slug || Slug(v.Name) == slug)) {
			return true
		}
	}
	return false
}

// FormatFile encodes a color scheme with name and light and/or dark palettes
// in canonical slot order.
// HasReadableContrast reports whether v's text meets MinTextContrast on its base.
func HasReadableContrast(v Variant) bool {
	return Contrast(v.Ramp[Text], v.Ramp[Base]) >= MinTextContrast
}

// FormatVariants encodes parsed variants back into canonical scheme YAML.
func FormatVariants(vs []Variant) ([]byte, error) {
	if len(vs) == 0 {
		return nil, fmt.Errorf("%w: it needs a name and a light or dark palette", ErrNotSchemeFile)
	}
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
