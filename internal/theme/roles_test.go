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

func TestDeriveRoleOverrides(t *testing.T) {
	mocha := Builtin.Lookup("catppuccin-mocha", true)
	var o RoleOverrides
	o.Set(RoleCard, core.RGB(0x112233))
	o.Set(RoleHover, core.RGBA(0xaabbcc, 0.25))
	o.Set(RoleAccent, core.RGB(0x2ec27e))
	o.Set(RoleIdentity0, core.RGB(0xabcdef))
	o.Set(RoleBackdrop2, core.RGB(0x654321))
	mocha.Overrides = o

	r := Derive(mocha, Look{})
	if r.Card != core.RGB(0x112233) {
		t.Errorf("Card = %#08x, want #112233ff", uint32(r.Card))
	}
	if r.Hover != core.RGBA(0xaabbcc, 0.25) {
		t.Errorf("Hover = %#08x, want #aabbcc40", uint32(r.Hover))
	}
	if r.Accent != core.RGB(0x2ec27e) {
		t.Errorf("Accent = %#08x, want #2ec27eff", uint32(r.Accent))
	}
	if r.Backdrop[0] != r.Accent || r.Backdrop[2] != core.RGB(0x654321) {
		t.Errorf("Backdrop = %+v", r.Backdrop)
	}
	if r.Identity[0] != core.RGB(0xabcdef) {
		t.Errorf("Identity[0] = %#08x, want #abcdefff", uint32(r.Identity[0]))
	}
	// Global user accent overrides the scheme's accent override, keeping its lightness.
	shifted := Derive(mocha, Look{Accent: config.AccentRed})
	if shifted.Accent == r.Accent {
		t.Errorf("global AccentRed did not shift overridden Accent")
	}
	// HighContrast keeps readable text floors even when muted text is overridden.
	var lowContrast RoleOverrides
	lowContrast.Set(RoleTextMuted, mocha.Ramp[Base])
	mocha.Overrides = lowContrast
	hc := Derive(mocha, Look{HighContrast: true})
	if c := Contrast(hc.TextMuted, hc.View); c < MinTextContrast {
		t.Errorf("HighContrast TextMuted contrast = %.2f < %.2f", c, MinTextContrast)
	}
}

func TestThemeColorsResolveAgainstScope(t *testing.T) {
	light := Builtin.Lookup("catppuccin-latte", false)
	dark := Builtin.Lookup("catppuccin-mocha", true)
	highContrast := Look{HighContrast: true}

	// Give each slot a distinct override, even when roles share a scheme color.
	customLight, customDark := light, dark
	for slot := RoleRail; slot < RoleIdentity0; slot++ {
		customLight.Overrides.Set(slot, core.RGB(0xf0f0c0+uint32(slot)))
		customDark.Overrides.Set(slot, core.RGB(0x102030+uint32(slot)))
	}

	cx := core.NewRoot(core.RootOptions{})
	t.Cleanup(cx.Dispose)
	for _, tc := range []struct {
		name        string
		light, dark Roles
	}{
		{"standard", Derive(light, Look{}), Derive(dark, Look{})},
		{"high contrast", Derive(light, highContrast), Derive(dark, highContrast)},
		{"custom", Derive(customLight, Look{}), Derive(customDark, Look{})},
	} {
		cx.SetTheme(Theme(tc.light, tc.dark))
		cx.SetSubtreeAppearance(core.AppearanceLight)
		assertThemeColors(t, tc.name+"/light", cx, tc.light)
		cx.SetSubtreeAppearance(core.AppearanceDark)
		assertThemeColors(t, tc.name+"/dark", cx, tc.dark)
	}
}

func assertThemeColors(t *testing.T, label string, cx *core.Scope, r Roles) {
	t.Helper()
	for _, c := range []struct {
		name        string
		token, want core.Color
	}{
		{"Rail", ColorRail, r.Rail},
		{"Sidebar", ColorSidebar, r.Sidebar},
		{"View", ColorView, r.View},
		{"Card", ColorCard, r.Card},
		{"Popover", ColorPopover, r.Popover},
		{"Field", ColorField, r.Field},
		{"Fill", ColorFill, r.Fill},
		{"FillStrong", ColorFillStrong, r.FillStrong},
		{"FillStronger", ColorFillStronger, r.FillStronger},
		{"Hover", ColorHover, r.Hover},
		{"Active", ColorActive, r.Active},
		{"Hairline", ColorHairline, r.Hairline},
		{"Border", ColorBorder, r.Border},
		{"Raised", ColorRaised, r.Raised},
		{"Text", ColorText, r.Text},
		{"TextSecondary", ColorTextSecondary, r.TextSecondary},
		{"TextMuted", ColorTextMuted, r.TextMuted},
		{"TextSubtle", ColorTextSubtle, r.TextSubtle},
		{"TextFaint", ColorTextFaint, r.TextFaint},
		{"Accent", ColorAccent, r.Accent},
		{"AccentHover", ColorAccentHover, r.AccentHover},
		{"AccentPressed", ColorAccentPressed, r.AccentPressed},
		{"OnAccent", ColorOnAccent, r.OnAccent},
		{"Focus", ColorFocus, r.Focus},
		{"Selection", ColorSelection, r.Selection},
		{"Danger", ColorDanger, r.Danger},
		{"Warning", ColorWarning, r.Warning},
		{"Success", ColorSuccess, r.Success},
		{"Info", ColorInfo, r.Info},
		{"Shadow", ColorShadow, r.Shadow},
		{"OnIdentity", ColorOnIdentity, r.OnIdentity},
		{"Inset", ColorInset, r.Hover.Over(r.Card)},
		{"Knob", ColorKnob, core.RGB(0xffffff)},
	} {
		if !c.token.IsDeferred() {
			t.Errorf("%s: Color%s is not deferred", label, c.name)
		}
		if got := cx.ResolveColor(c.token); got != c.want {
			t.Errorf("%s: Color%s = %#08x, want %#08x", label, c.name, uint32(got), uint32(c.want))
		}
	}
}

func TestRegistryWithCustomOverridesAndInserts(t *testing.T) {
	mocha := Builtin.Lookup("catppuccin-mocha", true)
	mocha.Ramp[Blue] = core.RGB(0x123456)
	mocha.ID = "custom-catppuccin-mocha-dark"
	mocha.Custom = true

	espresso := Variant{
		ID:     "custom-catppuccin-espresso-dark",
		Name:   "Catppuccin Espresso",
		Family: "Catppuccin",
		Flavor: "Espresso",
		Dark:   true,
		Ramp:   mocha.Ramp,
		Custom: true,
	}
	harbor := Variant{
		ID:     "custom-harbor-dark",
		Name:   "Harbor",
		Family: "Harbor",
		Dark:   true,
		Ramp:   mocha.Ramp,
		Custom: true,
	}

	reg := Builtin.WithCustom([]Variant{mocha, espresso, harbor})
	if got := reg.Lookup("catppuccin-mocha", true); !got.Custom || got.Ramp[Blue] != core.RGB(0x123456) || got.Flavor != "Mocha" {
		t.Fatalf("overridden catppuccin-mocha = %+v", got)
	}
	if got := reg.Lookup("catppuccin-macchiato", true); got.Custom || got.ID != "catppuccin-macchiato" {
		t.Fatalf("sibling macchiato altered = %+v", got)
	}
	darkMembers := reg.Members("Catppuccin", true)
	if len(darkMembers) != 4 || darkMembers[0].ID != "catppuccin-mocha" || darkMembers[3].Flavor != "Espresso" {
		t.Fatalf("Catppuccin dark members = %+v", darkMembers)
	}
	if got := reg.Lookup("custom-harbor-dark", true); got.Family != "Harbor" {
		t.Fatalf("appended Harbor = %+v", got)
	}
}
