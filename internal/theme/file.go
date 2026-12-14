// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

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
func ParseFile(data []byte) ([]Variant, error) {
	var f struct {
		Name  string            `yaml:"name"`
		Light map[string]string `yaml:"light"`
		Dark  map[string]string `yaml:"dark"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotSchemeFile, err)
	}
	name := strings.TrimSpace(f.Name)
	slug := Slug(name)
	if slug == "" || (f.Light == nil && f.Dark == nil) {
		return nil, fmt.Errorf("%w: it needs a name and a light or dark palette", ErrNotSchemeFile)
	}
	if Builtin.hasFamily(name) {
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

func (r Registry) hasFamily(name string) bool {
	for _, v := range r.Variants {
		if strings.EqualFold(v.Family, name) {
			return true
		}
	}
	return false
}

// LoadDir reads the scheme files in dir, skipping those that do not parse
// and reporting why.
func LoadDir(dir string) ([]Variant, []error) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	var out []Variant
	var errs []error
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err == nil {
			var vs []Variant
			if vs, err = ParseFile(data); err == nil {
				out = append(out, vs...)
				continue
			}
		}
		errs = append(errs, fmt.Errorf("%s: %w", p, err))
	}
	return out, errs
}
