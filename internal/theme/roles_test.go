// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

// near reports whether a and b differ by at most d in every channel.
func near(a, b core.Color, d float64) bool {
	ar, ag, ab, _ := a.Components()
	br, bg, bb, _ := b.Components()
	for _, x := range []float64{ar - br, ag - bg, ab - bb} {
		if x*255 > d || x*255 < -d {
			return false
		}
	}
	return true
}

// The surfaces between Catppuccin's slots were drawn by hand for Mocha;
// deriving them from each scheme's own slots must keep Mocha's look.
func TestDeriveKeepsMochaSurfaces(t *testing.T) {
	r := Derive(Builtin.Lookup("catppuccin-mocha", true), Look{})
	for _, c := range []struct {
		name      string
		got, want core.Color
	}{
		{"Card", r.Card, core.RGB(0x242536)},
		{"Popover", r.Popover, core.RGB(0x27283b)},
		{"Field", r.Field, core.RGB(0x161622)},
	} {
		if !near(c.got, c.want, 2) {
			t.Errorf("%s = %#08x, want about %#08x", c.name, uint32(c.got), uint32(c.want))
		}
	}
}

func TestDeriveReadableInEveryVariant(t *testing.T) {
	for _, v := range Builtin.Variants {
		for _, c := range []config.Contrast{config.ContrastSoft, config.ContrastStandard, config.ContrastHard} {
			r := Derive(v, Look{Contrast: c})
			for _, s := range []core.Color{r.View, r.Card, r.Popover, r.Field} {
				if s.Dark() != v.Dark {
					t.Errorf("%s/%s surface %#08x has the wrong appearance", v.ID, c, uint32(s))
				}
			}
			if x := Contrast(r.Accent, r.OnAccent); x < 3 {
				t.Errorf("%s/%s OnAccent contrasts %.2f", v.ID, c, x)
			}
		}
	}
}

// Soft backgrounds stay as close to the text as it reads, so a scheme
// whose text barely reads on its own backgrounds has no softer level.
func TestContrastLevelsOrderBackgrounds(t *testing.T) {
	for _, v := range Builtin.Variants {
		text := func(c config.Contrast) float64 {
			r := Derive(v, Look{Contrast: c})
			return Contrast(r.View, r.Text)
		}
		soft, standard, hard := text(config.ContrastSoft), text(config.ContrastStandard), text(config.ContrastHard)
		if soft > standard || standard >= hard || soft < MinTextContrast {
			t.Errorf("%s text contrasts soft %.2f, standard %.2f, hard %.2f", v.ID, soft, standard, hard)
		}
	}
}

func TestHighContrastMeetsWCAG(t *testing.T) {
	for _, v := range Builtin.Variants {
		r := Derive(v, Look{Contrast: config.ContrastSoft, HighContrast: true})
		if hard := Derive(v, Look{Contrast: config.ContrastHard}); r.View != hard.View {
			t.Errorf("%s view %#08x, want the hard %#08x", v.ID, uint32(r.View), uint32(hard.View))
		}
		for _, bg := range []core.Color{r.View, r.Card} {
			for _, c := range []struct {
				name  string
				fg    core.Color
				least float64
			}{
				{"TextSecondary", r.TextSecondary, MinTextContrast},
				{"TextMuted", r.TextMuted, MinTextContrast},
				{"TextSubtle", r.TextSubtle, MinUIContrast},
				{"TextFaint", r.TextFaint, MinUIContrast},
			} {
				if x := Contrast(c.fg, bg); x < c.least {
					t.Errorf("%s %s contrasts %.2f on %#08x, want %v", v.ID, c.name, x, uint32(bg), c.least)
				}
			}
		}
	}
}

func TestCustomAccentTakesItsHue(t *testing.T) {
	for _, v := range Builtin.Variants {
		r := Derive(v, Look{Accent: config.CustomAccent(0x2ec27e)})
		if d := math.Abs(Hue(r.Accent) - Hue(core.RGB(0x2ec27e))); math.Min(d, 360-d) > 4 {
			t.Errorf("%s custom green gave hue %.0f", v.ID, Hue(r.Accent))
		}
	}
}

func TestSystemAccentTakesItsHue(t *testing.T) {
	mocha := Builtin.Lookup("catppuccin-mocha", true)
	own := Derive(mocha, Look{}).Accent
	if got := Derive(mocha, Look{Accent: config.AccentSystem}).Accent; got != own {
		t.Errorf("no system accent gave %#08x, want the scheme's %#08x", uint32(got), uint32(own))
	}
	for _, v := range Builtin.Variants {
		for _, sys := range []core.Color{core.RGB(0xe01b24), core.RGB(0x2ec27e), core.RGB(0x9141ac)} {
			r := Derive(v, Look{Accent: config.AccentSystem, SystemAccent: sys})
			if d := math.Abs(Hue(r.Accent) - Hue(sys)); math.Min(d, 360-d) > 4 {
				t.Errorf("%s system %#08x gave hue %.0f, want %.0f", v.ID, uint32(sys), Hue(r.Accent), Hue(sys))
			}
			if x := Contrast(r.Accent, r.OnAccent); x < 3 {
				t.Errorf("%s system %#08x OnAccent contrasts %.2f", v.ID, uint32(sys), x)
			}
		}
	}
}
