// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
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
	r := Derive(Lookup("catppuccin-mocha", true), config.ContrastStandard, config.AccentDefault)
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
	for _, v := range Builtin {
		for _, c := range []config.Contrast{config.ContrastSoft, config.ContrastStandard, config.ContrastHard} {
			r := Derive(v, c, config.AccentDefault)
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
