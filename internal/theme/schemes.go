// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
)

// Slot names one color of a Ramp. Ramps keep Catppuccin's 26 slots, from
// rosewater to crust; the Blue slot carries each scheme's primary accent.
type Slot int

const (
	Rosewater Slot = iota
	Flamingo
	Pink
	Mauve
	Red
	Maroon
	Peach
	Yellow
	Green
	Teal
	Sky
	Sapphire
	Blue
	Lavender
	Text
	Subtext1
	Subtext0
	Overlay2
	Overlay1
	Overlay0
	Surface2
	Surface1
	Surface0
	Base
	Mantle
	Crust
	slotCount
)

// Ramp is a scheme's colors in one appearance, indexed by Slot. Shades a
// scheme does not define are interpolated between its nearest official ones.
type Ramp [slotCount]core.Color

// withTail returns r with its last len(tail) slots, the backgrounds ending
// in base, mantle and crust, replaced.
func (r Ramp) withTail(tail ...core.Color) Ramp {
	copy(r[slotCount-Slot(len(tail)):], tail)
	return r
}

// Variant is a color scheme in one appearance. Variants of one scheme share
// a Family; Flavor names a variant among its family's others of the same
// appearance, and is empty for the only one.
type Variant struct {
	ID     string
	Name   string
	Family string
	Flavor string
	Dark   bool
	Ramp   Ramp
	// Soft and Hard replace the ramp's last slots for lower and higher
	// contrast, where the scheme defines them.
	Soft, Hard []core.Color
	// Overrides holds optional per-role color overrides applied by Derive.
	Overrides RoleOverrides
	// Custom marks a variant the user imported.
	Custom bool
}

// Backgrounds a scheme does not define for soft and hard contrast move this
// share of the way toward its first surface or away from its text, about
// as far as Gruvbox's official ones moved from its medium.
const softShift, hardShift = 0.4, 0.3

// RampFor is v's ramp at contrast c: the scheme's own soft or hard
// backgrounds where it defines them, else its base, mantle and crust moved
// toward its first surface for soft, as far as its text stays readable, or
// toward black (dark) or white (light) for hard.
func (v Variant) RampFor(c config.Contrast) Ramp {
	switch c {
	case config.ContrastSoft:
		if v.Soft != nil {
			return v.Ramp.withTail(v.Soft...)
		}
		// Softer backgrounds near the text, so ease off until it stays readable.
		for t := float32(softShift); t > 0; t -= 0.05 {
			if r := v.Ramp.shiftBackgrounds(v.Ramp[Surface0], t); Contrast(r[Text], r[Base]) >= MinTextContrast {
				return r
			}
		}
		return v.Ramp
	case config.ContrastHard:
		if v.Hard != nil {
			return v.Ramp.withTail(v.Hard...)
		}
		away := core.RGB(0xffffff)
		if v.Dark {
			away = core.RGB(0x000000)
		}
		return v.Ramp.shiftBackgrounds(away, hardShift)
	}
	return v.Ramp
}

func (r Ramp) shiftBackgrounds(to core.Color, t float32) Ramp {
	for _, s := range []Slot{Base, Mantle, Crust} {
		r[s] = nsui.Mix(r[s], to, t)
	}
	return r
}

// Registry is the variants to choose from, grouped by family in display order.
type Registry struct {
	Variants []Variant
}

// Builtin is the registry of the built-in variants.
var Builtin = Registry{Variants: builtinVariants}

// WithCustom merges custom variants into r: a variant matching an existing
// one replaces it in place (preserving its ID and family grouping), while new
// variants join their family or append to the end.
func (r Registry) WithCustom(custom []Variant) Registry {
	if r.Variants == nil && len(custom) == 0 {
		return r
	}
	out := make([]Variant, len(r.Variants))
	copy(out, r.Variants)
	for _, c := range custom {
		if idx := matchVariantIndex(out, c); idx >= 0 {
			existing := out[idx]
			c.ID = existing.ID
			c.Family = existing.Family
			if c.Flavor == "" {
				c.Flavor = existing.Flavor
			}
			if c.Name == "" || strings.EqualFold(c.Name, existing.Family) {
				c.Name = existing.Name
			}
			c.Custom = true
			out[idx] = c
			continue
		}
		c.Custom = true
		if pos := familyInsertIndex(out, c.Family); pos >= 0 {
			out = slices.Insert(out, pos, c)
		} else {
			out = append(out, c)
		}
	}
	return Registry{Variants: out}
}

func sameSchemeName(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	sa, sb := Slug(a), Slug(b)
	return sa != "" && sa == sb
}

// MatchVariant finds the variant in r that matches c by ID, full Name, or
// (Family, Dark, Flavor), falling back to the family's default variant for that
// appearance only when c leaves Flavor empty.
func (r Registry) MatchVariant(c Variant) (Variant, bool) {
	if idx := matchVariantIndex(r.Variants, c); idx >= 0 {
		return r.Variants[idx], true
	}
	return Variant{}, false
}

func matchVariantIndex(variants []Variant, c Variant) int {
	if c.ID != "" {
		for i, v := range variants {
			if v.ID == c.ID {
				return i
			}
		}
	}
	if c.Name != "" && c.Flavor == "" {
		for i, v := range variants {
			if v.Dark == c.Dark && sameSchemeName(v.Name, c.Name) && !sameSchemeName(v.Family, c.Name) {
				return i
			}
		}
	}
	var sameAppearance []int
	for i, v := range variants {
		if v.Dark == c.Dark && sameSchemeName(v.Family, c.Family) {
			sameAppearance = append(sameAppearance, i)
		}
	}
	if len(sameAppearance) == 0 {
		return -1
	}
	if c.Flavor != "" {
		for _, idx := range sameAppearance {
			if sameSchemeName(variants[idx].Flavor, c.Flavor) {
				return idx
			}
		}
		return -1
	}
	// When no flavor is specified, match the single variant or default member.
	return sameAppearance[0]
}

func familyInsertIndex(variants []Variant, family string) int {
	last := -1
	for i, v := range variants {
		if sameSchemeName(v.Family, family) {
			last = i
		}
	}
	if last < 0 {
		return -1
	}
	return last + 1
}

// Lookup returns the variant id names in the given appearance, or the
// default one there (each family's first variant of an appearance is its
// default, and the first family's the app's) when id is empty, unknown, or
// of the other appearance.
func (r Registry) Lookup(id string, dark bool) Variant {
	var fallback *Variant
	for i := range r.Variants {
		v := &r.Variants[i]
		if v.Dark != dark {
			continue
		}
		if v.ID == id {
			return *v
		}
		if fallback == nil {
			fallback = v
		}
	}
	if fallback != nil {
		return *fallback
	}
	return Variant{}
}

// Families lists the names of the families with a variant in the given
// appearance, in display order.
func (r Registry) Families(dark bool) []string {
	var out []string
	for _, v := range r.Variants {
		if v.Dark == dark && !slices.Contains(out, v.Family) {
			out = append(out, v.Family)
		}
	}
	return out
}

// Members lists family's variants of the given appearance, its default first.
func (r Registry) Members(family string, dark bool) []Variant {
	out := []Variant{}
	for _, v := range r.Variants {
		if v.Family == family && v.Dark == dark {
			out = append(out, v)
		}
	}
	return out
}

// builtinVariants lists the built-in variants, grouped by family in display order.
var builtinVariants = []Variant{
	// Catppuccin: catppuccin.com/palette.
	{
		ID: "catppuccin-mocha", Name: "Catppuccin Mocha", Family: "Catppuccin", Flavor: "Mocha", Dark: true,
		Ramp: Ramp{
			core.RGB(0xf5e0dc), core.RGB(0xf2cdcd), core.RGB(0xf5c2e7), core.RGB(0xcba6f7),
			core.RGB(0xf38ba8), core.RGB(0xeba0ac), core.RGB(0xfab387), core.RGB(0xf9e2af),
			core.RGB(0xa6e3a1), core.RGB(0x94e2d5), core.RGB(0x89dceb), core.RGB(0x74c7ec),
			core.RGB(0x89b4fa), core.RGB(0xb4befe), core.RGB(0xcdd6f4), core.RGB(0xbac2de),
			core.RGB(0xa6adc8), core.RGB(0x9399b2), core.RGB(0x7f849c), core.RGB(0x6c7086),
			core.RGB(0x585b70), core.RGB(0x45475a), core.RGB(0x313244), core.RGB(0x1e1e2e),
			core.RGB(0x181825), core.RGB(0x11111b),
		},
	},
	{
		ID: "catppuccin-macchiato", Name: "Catppuccin Macchiato", Family: "Catppuccin", Flavor: "Macchiato", Dark: true,
		Ramp: Ramp{
			core.RGB(0xf4dbd6), core.RGB(0xf0c6c6), core.RGB(0xf5bde6), core.RGB(0xc6a0f6),
			core.RGB(0xed8796), core.RGB(0xee99a0), core.RGB(0xf5a97f), core.RGB(0xeed49f),
			core.RGB(0xa6da95), core.RGB(0x8bd5ca), core.RGB(0x91d7e3), core.RGB(0x7dc4e4),
			core.RGB(0x8aadf4), core.RGB(0xb7bdf8), core.RGB(0xcad3f5), core.RGB(0xb8c0e0),
			core.RGB(0xa5adcb), core.RGB(0x939ab7), core.RGB(0x8087a2), core.RGB(0x6e738d),
			core.RGB(0x5b6078), core.RGB(0x494d64), core.RGB(0x363a4f), core.RGB(0x24273a),
			core.RGB(0x1e2030), core.RGB(0x181926),
		},
	},
	{
		ID: "catppuccin-frappe", Name: "Catppuccin Frappé", Family: "Catppuccin", Flavor: "Frappé", Dark: true,
		Ramp: Ramp{
			core.RGB(0xf2d5cf), core.RGB(0xeebebe), core.RGB(0xf4b8e4), core.RGB(0xca9ee6),
			core.RGB(0xe78284), core.RGB(0xea999c), core.RGB(0xef9f76), core.RGB(0xe5c890),
			core.RGB(0xa6d189), core.RGB(0x81c8be), core.RGB(0x99d1db), core.RGB(0x85c1dc),
			core.RGB(0x8caaee), core.RGB(0xbabbf1), core.RGB(0xc6d0f5), core.RGB(0xb5bfe2),
			core.RGB(0xa5adce), core.RGB(0x949cbb), core.RGB(0x838ba7), core.RGB(0x737994),
			core.RGB(0x626880), core.RGB(0x51576d), core.RGB(0x414559), core.RGB(0x303446),
			core.RGB(0x292c3c), core.RGB(0x232634),
		},
	},
	{
		ID: "catppuccin-latte", Name: "Catppuccin Latte", Family: "Catppuccin", Dark: false,
		Ramp: Ramp{
			core.RGB(0xdc8a78), core.RGB(0xdd7878), core.RGB(0xea76cb), core.RGB(0x8839ef),
			core.RGB(0xd20f39), core.RGB(0xe64553), core.RGB(0xfe640b), core.RGB(0xdf8e1d),
			core.RGB(0x40a02b), core.RGB(0x179299), core.RGB(0x04a5e5), core.RGB(0x209fb5),
			core.RGB(0x1e66f5), core.RGB(0x7287fd), core.RGB(0x4c4f69), core.RGB(0x5c5f77),
			core.RGB(0x6c6f85), core.RGB(0x7c7f93), core.RGB(0x8c8fa1), core.RGB(0x9ca0b0),
			core.RGB(0xacb0be), core.RGB(0xbcc0cc), core.RGB(0xccd0da), core.RGB(0xeff1f5),
			core.RGB(0xe6e9ef), core.RGB(0xdce0e8),
		},
	},
	// Rosé Pine: rosepinetheme.com.
	{
		ID: "rose-pine", Name: "Rosé Pine", Family: "Rosé Pine", Flavor: "Main", Dark: true,
		Ramp: Ramp{
			core.RGB(0xebbcba), core.RGB(0xebbcba), core.RGB(0xeb6f92), core.RGB(0xc4a7e7),
			core.RGB(0xeb6f92), core.RGB(0xebbcba), core.RGB(0xf6c177), core.RGB(0xf6c177),
			core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x31748f),
			core.RGB(0x9ccfd8), core.RGB(0xc4a7e7), core.RGB(0xe0def4), core.RGB(0xb8b5d0),
			core.RGB(0x908caa), core.RGB(0x7f7b98), core.RGB(0x6e6a86), core.RGB(0x5e5a75),
			core.RGB(0x524f67), core.RGB(0x403d52), core.RGB(0x26233a), core.RGB(0x191724),
			core.RGB(0x15131f), core.RGB(0x110f1a),
		},
	},
	{
		ID: "rose-pine-moon", Name: "Rosé Pine Moon", Family: "Rosé Pine", Flavor: "Moon", Dark: true,
		Ramp: Ramp{
			core.RGB(0xea9a97), core.RGB(0xea9a97), core.RGB(0xeb6f92), core.RGB(0xc4a7e7),
			core.RGB(0xeb6f92), core.RGB(0xea9a97), core.RGB(0xf6c177), core.RGB(0xf6c177),
			core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x3e8fb0),
			core.RGB(0x9ccfd8), core.RGB(0xc4a7e7), core.RGB(0xe0def4), core.RGB(0xb8b5d0),
			core.RGB(0x908caa), core.RGB(0x7f7b98), core.RGB(0x6e6a86), core.RGB(0x5f5b78),
			core.RGB(0x56526e), core.RGB(0x44415a), core.RGB(0x393552), core.RGB(0x232136),
			core.RGB(0x1f1d30), core.RGB(0x1a1828),
		},
	},
	{
		ID: "rose-pine-dawn", Name: "Rosé Pine Dawn", Family: "Rosé Pine", Dark: false,
		Ramp: Ramp{
			core.RGB(0xd7827e), core.RGB(0xd7827e), core.RGB(0xb4637a), core.RGB(0x907aa9),
			core.RGB(0xb4637a), core.RGB(0xd7827e), core.RGB(0xea9d34), core.RGB(0xea9d34),
			core.RGB(0x56949f), core.RGB(0x56949f), core.RGB(0x56949f), core.RGB(0x286983),
			core.RGB(0x286983), core.RGB(0x907aa9), core.RGB(0x575279), core.RGB(0x686486),
			core.RGB(0x797593), core.RGB(0x88849c), core.RGB(0x9893a5), core.RGB(0xaca7b7),
			core.RGB(0xcecacd), core.RGB(0xdfdad9), core.RGB(0xebe4de), core.RGB(0xfaf4ed),
			core.RGB(0xf4ede8), core.RGB(0xf2e9e1),
		},
	},
	// Tokyo Night: folke/tokyonight.nvim.
	{
		ID: "tokyo-night", Name: "Tokyo Night", Family: "Tokyo Night", Flavor: "Night", Dark: true,
		Ramp: tokyoNight,
	},
	{
		ID: "tokyo-night-storm", Name: "Tokyo Night Storm", Family: "Tokyo Night", Flavor: "Storm", Dark: true,
		Ramp: tokyoNight.withTail(core.RGB(0x2f3549), core.RGB(0x24283b), core.RGB(0x1f2335), core.RGB(0x1b1e2d)),
	},
	{
		ID: "tokyo-night-moon", Name: "Tokyo Night Moon", Family: "Tokyo Night", Flavor: "Moon", Dark: true,
		Ramp: Ramp{
			core.RGB(0xff757f), core.RGB(0xff757f), core.RGB(0xfca7ea), core.RGB(0xc099ff),
			core.RGB(0xff757f), core.RGB(0xc53b53), core.RGB(0xff966c), core.RGB(0xffc777),
			core.RGB(0xc3e88d), core.RGB(0x4fd6be), core.RGB(0x86e1fc), core.RGB(0x65bcff),
			core.RGB(0x82aaff), core.RGB(0x89ddff), core.RGB(0xc8d3f5), core.RGB(0xa9b8e8),
			core.RGB(0x828bb8), core.RGB(0x737aa2), core.RGB(0x636da6), core.RGB(0x545c7e),
			core.RGB(0x444a73), core.RGB(0x3b4261), core.RGB(0x2f334d), core.RGB(0x222436),
			core.RGB(0x1e2030), core.RGB(0x191a2a),
		},
	},
	{
		ID: "tokyo-night-day", Name: "Tokyo Night Day", Family: "Tokyo Night", Dark: false,
		Ramp: Ramp{
			core.RGB(0xf52a65), core.RGB(0xf52a65), core.RGB(0x9854f1), core.RGB(0x7847bd),
			core.RGB(0xf52a65), core.RGB(0xc64343), core.RGB(0xb15c00), core.RGB(0x8c6c3e),
			core.RGB(0x587539), core.RGB(0x118c74), core.RGB(0x007197), core.RGB(0x188092),
			core.RGB(0x2e7de9), core.RGB(0x006a83), core.RGB(0x3760bf), core.RGB(0x6172b0),
			core.RGB(0x68709a), core.RGB(0x8990b3), core.RGB(0x848cb5), core.RGB(0xa1a6c5),
			core.RGB(0xa8aecb), core.RGB(0xb7c1e3), core.RGB(0xc4c8da), core.RGB(0xe1e2e7),
			core.RGB(0xd0d5e3), core.RGB(0xc8ccdb),
		},
	},
	// Dracula and its light theme Alucard: draculatheme.com/spec.
	{
		ID: "dracula", Name: "Dracula", Family: "Dracula", Dark: true,
		Ramp: Ramp{
			core.RGB(0xff79c6), core.RGB(0xff79c6), core.RGB(0xff79c6), core.RGB(0xbd93f9),
			core.RGB(0xff5555), core.RGB(0xff6e6e), core.RGB(0xffb86c), core.RGB(0xf1fa8c),
			core.RGB(0x50fa7b), core.RGB(0x8be9fd), core.RGB(0xa4ffff), core.RGB(0x8be9fd),
			core.RGB(0xbd93f9), core.RGB(0xd6acff), core.RGB(0xf8f8f2), core.RGB(0xbcc2d3),
			core.RGB(0x9ea8c3), core.RGB(0x808db4), core.RGB(0x6272a4), core.RGB(0x535c7f),
			core.RGB(0x4b4f68), core.RGB(0x44475a), core.RGB(0x343746), core.RGB(0x282a36),
			core.RGB(0x21222c), core.RGB(0x191a21),
		},
	},
	{
		ID: "alucard", Name: "Alucard", Family: "Dracula", Dark: false,
		Ramp: Ramp{
			core.RGB(0xa34d14), core.RGB(0xcb3a2a), core.RGB(0xa3144d), core.RGB(0x644ac9),
			core.RGB(0xcb3a2a), core.RGB(0xa3144d), core.RGB(0xa34d14), core.RGB(0x846e15),
			core.RGB(0x14710a), core.RGB(0x036a96), core.RGB(0x036a96), core.RGB(0x036a96),
			core.RGB(0x644ac9), core.RGB(0x644ac9), core.RGB(0x1f1f1f), core.RGB(0x3a3845),
			core.RGB(0x55536a), core.RGB(0x635d97), core.RGB(0x8a85b0), core.RGB(0xa9a5c4),
			core.RGB(0xc4c1d6), core.RGB(0xcfcfde), core.RGB(0xe6e2d0), core.RGB(0xfffbeb),
			core.RGB(0xf5f0dc), core.RGB(0xece6cf),
		},
	},
	// Nord: nordtheme.com.
	{
		ID: "nord", Name: "Nord", Family: "Nord", Dark: true,
		Ramp: Ramp{
			core.RGB(0xd08770), core.RGB(0xbf616a), core.RGB(0xb48ead), core.RGB(0xb48ead),
			core.RGB(0xbf616a), core.RGB(0xbf616a), core.RGB(0xd08770), core.RGB(0xebcb8b),
			core.RGB(0xa3be8c), core.RGB(0x8fbcbb), core.RGB(0x88c0d0), core.RGB(0x81a1c1),
			core.RGB(0x88c0d0), core.RGB(0x81a1c1), core.RGB(0xeceff4), core.RGB(0xe5e9f0),
			core.RGB(0xd8dee9), core.RGB(0x94a1b8), core.RGB(0x7b88a1), core.RGB(0x616e88),
			core.RGB(0x4c566a), core.RGB(0x434c5e), core.RGB(0x3b4252), core.RGB(0x2e3440),
			core.RGB(0x292e39), core.RGB(0x242933),
		},
	},
	{
		ID: "nord-light", Name: "Nord", Family: "Nord", Dark: false,
		Ramp: Ramp{
			core.RGB(0xd08770), core.RGB(0xbf616a), core.RGB(0xb48ead), core.RGB(0xb48ead),
			core.RGB(0xbf616a), core.RGB(0xbf616a), core.RGB(0xd08770), core.RGB(0xebcb8b),
			core.RGB(0xa3be8c), core.RGB(0x8fbcbb), core.RGB(0x88c0d0), core.RGB(0x81a1c1),
			core.RGB(0x5e81ac), core.RGB(0x81a1c1), core.RGB(0x2e3440), core.RGB(0x3b4252),
			core.RGB(0x4c566a), core.RGB(0x5c677d), core.RGB(0x6c788e), core.RGB(0x8f9bb0),
			core.RGB(0xb8c2d4), core.RGB(0xc9d1df), core.RGB(0xd8dee9), core.RGB(0xeceff4),
			core.RGB(0xe5e9f0), core.RGB(0xd8dee9),
		},
	},
	// Gruvbox: morhetz/gruvbox, with bg0_s and bg0_h for soft and hard.
	{
		ID: "gruvbox-dark", Name: "Gruvbox", Family: "Gruvbox", Dark: true,
		Ramp: Ramp{
			core.RGB(0xfe8019), core.RGB(0xfb4934), core.RGB(0xd3869b), core.RGB(0xd3869b),
			core.RGB(0xfb4934), core.RGB(0xcc241d), core.RGB(0xfe8019), core.RGB(0xfabd2f),
			core.RGB(0xb8bb26), core.RGB(0x8ec07c), core.RGB(0x8ec07c), core.RGB(0x83a598),
			core.RGB(0x83a598), core.RGB(0x83a598), core.RGB(0xebdbb2), core.RGB(0xd5c4a1),
			core.RGB(0xbdae93), core.RGB(0xa89984), core.RGB(0x928374), core.RGB(0x7c6f64),
			core.RGB(0x665c54), core.RGB(0x504945), core.RGB(0x3c3836), core.RGB(0x282828),
			core.RGB(0x242424), core.RGB(0x1d2021),
		},
		Soft: []core.Color{core.RGB(0x32302f), core.RGB(0x2a2827), core.RGB(0x252423)},
		Hard: []core.Color{core.RGB(0x1d2021), core.RGB(0x191b1c), core.RGB(0x141617)},
	},
	{
		ID: "gruvbox-light", Name: "Gruvbox", Family: "Gruvbox", Dark: false,
		Ramp: Ramp{
			core.RGB(0xd65d0e), core.RGB(0xcc241d), core.RGB(0x8f3f71), core.RGB(0xb16286),
			core.RGB(0x9d0006), core.RGB(0xcc241d), core.RGB(0xaf3a03), core.RGB(0xb57614),
			core.RGB(0x79740e), core.RGB(0x427b58), core.RGB(0x689d6a), core.RGB(0x458588),
			core.RGB(0x076678), core.RGB(0x458588), core.RGB(0x3c3836), core.RGB(0x504945),
			core.RGB(0x665c54), core.RGB(0x7c6f64), core.RGB(0x928374), core.RGB(0xa89984),
			core.RGB(0xbdae93), core.RGB(0xd5c4a1), core.RGB(0xebdbb2), core.RGB(0xfbf1c7),
			core.RGB(0xf2e5bc), core.RGB(0xe8d7ab),
		},
		Soft: []core.Color{core.RGB(0xf2e5bc), core.RGB(0xe9dcb1), core.RGB(0xe0d0a5)},
		Hard: []core.Color{core.RGB(0xf9f5d7), core.RGB(0xf2e9c3), core.RGB(0xebdbb2)},
	},
	// Everforest: sainnhe/everforest, medium with soft and hard.
	{
		ID: "everforest-dark", Name: "Everforest", Family: "Everforest", Dark: true,
		Ramp: Ramp{
			core.RGB(0xe69875), core.RGB(0xe67e80), core.RGB(0xd699b6), core.RGB(0xd699b6),
			core.RGB(0xe67e80), core.RGB(0xe67e80), core.RGB(0xe69875), core.RGB(0xdbbc7f),
			core.RGB(0xa7c080), core.RGB(0x83c092), core.RGB(0x7fbbb3), core.RGB(0x7fbbb3),
			core.RGB(0x7fbbb3), core.RGB(0xd699b6), core.RGB(0xd3c6aa), core.RGB(0xb8b8a5),
			core.RGB(0x9da9a0), core.RGB(0x859289), core.RGB(0x7a8478), core.RGB(0x56635f),
			core.RGB(0x4f585e), core.RGB(0x475258), core.RGB(0x3d484d), core.RGB(0x2d353b),
			core.RGB(0x232a2e), core.RGB(0x1e2326),
		},
		Soft: []core.Color{core.RGB(0x5d6b66), core.RGB(0x555f66), core.RGB(0x4d5960), core.RGB(0x434f55), core.RGB(0x333c43), core.RGB(0x293136), core.RGB(0x252b30)},
		Hard: []core.Color{core.RGB(0x4f5b58), core.RGB(0x495156), core.RGB(0x414b50), core.RGB(0x374145), core.RGB(0x272e33), core.RGB(0x1e2326), core.RGB(0x1a1e21)},
	},
	{
		ID: "everforest-light", Name: "Everforest", Family: "Everforest", Dark: false,
		Ramp: Ramp{
			core.RGB(0xf57d26), core.RGB(0xf85552), core.RGB(0xdf69ba), core.RGB(0xdf69ba),
			core.RGB(0xf85552), core.RGB(0xf85552), core.RGB(0xf57d26), core.RGB(0xdfa000),
			core.RGB(0x8da101), core.RGB(0x35a77c), core.RGB(0x3a94c5), core.RGB(0x3a94c5),
			core.RGB(0x3a94c5), core.RGB(0xdf69ba), core.RGB(0x5c6a72), core.RGB(0x6f7d7a),
			core.RGB(0x829181), core.RGB(0x939f91), core.RGB(0xa6b0a0), core.RGB(0xbdc3af),
			core.RGB(0xd3cfba), core.RGB(0xe0dcc7), core.RGB(0xe6e2cc), core.RGB(0xfdf6e3),
			core.RGB(0xf4f0d9), core.RGB(0xefebd4),
		},
		Soft: []core.Color{core.RGB(0xb9c0ab), core.RGB(0xcbc6ae), core.RGB(0xd8d3ba), core.RGB(0xddd8be), core.RGB(0xf3ead3), core.RGB(0xeae4ca), core.RGB(0xe5dfc5)},
		Hard: []core.Color{core.RGB(0xbec5b2), core.RGB(0xd9d6c4), core.RGB(0xe8e5d5), core.RGB(0xedeada), core.RGB(0xfffbef), core.RGB(0xf8f5e4), core.RGB(0xf2efdf)},
	},
	// Graphite: base16 Graphite.
	{
		ID: "graphite", Name: "Graphite", Family: "Graphite", Dark: true,
		Ramp: Ramp{
			core.RGB(0xab4642), core.RGB(0xdc9656), core.RGB(0xba8baf), core.RGB(0xba8baf),
			core.RGB(0xab4642), core.RGB(0xa16946), core.RGB(0xdc9656), core.RGB(0xf7ca88),
			core.RGB(0xa1b56c), core.RGB(0x86c1b9), core.RGB(0x86c1b9), core.RGB(0x7cafc4),
			core.RGB(0x7cafc4), core.RGB(0xba8baf), core.RGB(0xf2f4f8), core.RGB(0xe2e6eb),
			core.RGB(0x9d9fa1), core.RGB(0xaaadb0), core.RGB(0x818283), core.RGB(0x575757),
			core.RGB(0x414141), core.RGB(0x2b2b2b), core.RGB(0x1e1e1e), core.RGB(0x141414),
			core.RGB(0x0d0d0d), core.RGB(0x090909),
		},
	},
	{
		ID: "graphite-light", Name: "Graphite Light", Family: "Graphite", Dark: false,
		Ramp: Ramp{
			core.RGB(0xab4642), core.RGB(0xdc9656), core.RGB(0xba8baf), core.RGB(0xba8baf),
			core.RGB(0xab4642), core.RGB(0xa16946), core.RGB(0xdc9656), core.RGB(0xf7ca88),
			core.RGB(0xa1b56c), core.RGB(0x86c1b9), core.RGB(0x86c1b9), core.RGB(0x7cafc2),
			core.RGB(0x7cafc2), core.RGB(0xba8baf), core.RGB(0x383838), core.RGB(0x585858),
			core.RGB(0x7a7a7a), core.RGB(0x7e7e7e), core.RGB(0x9b9b9b), core.RGB(0xb8b8b8),
			core.RGB(0xc8c8c8), core.RGB(0xd8d8d8), core.RGB(0xe0e0e0), core.RGB(0xf8f8f8),
			core.RGB(0xf0f0f0), core.RGB(0xe8e8e8),
		},
	},
}

var tokyoNight = Ramp{
	core.RGB(0xf7768e), core.RGB(0xf7768e), core.RGB(0xbb9af7), core.RGB(0x9d7cd8),
	core.RGB(0xf7768e), core.RGB(0xdb4b4b), core.RGB(0xff9e64), core.RGB(0xe0af68),
	core.RGB(0x9ece6a), core.RGB(0x73daca), core.RGB(0x7dcfff), core.RGB(0x2ac3de),
	core.RGB(0x7aa2f7), core.RGB(0x89ddff), core.RGB(0xc0caf5), core.RGB(0xa9b1d6),
	core.RGB(0x9aa5ce), core.RGB(0x737aa2), core.RGB(0x565f89), core.RGB(0x545c7e),
	core.RGB(0x414868), core.RGB(0x3b4261), core.RGB(0x292e42), core.RGB(0x1a1b26),
	core.RGB(0x16161e), core.RGB(0x0f0f14),
}
