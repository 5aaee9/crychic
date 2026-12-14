// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
)

// Roles are the colors Crychic draws with in one appearance, named by what
// they do rather than by the scheme slot they come from.
type Roles struct {
	// Surfaces from the window's edge inward, then floating ones.
	Rail, Sidebar, View, Card, Popover, Field core.Color
	// Opaque neutral fills, from faint to strong.
	Fill, FillStrong, FillStronger core.Color
	// Hover and Active tint what is under the pointer and what is held or
	// selected; Hairline and Border are separators and outlines.
	Hover, Active, Hairline, Border core.Color
	// Raised is the selected segment of a toggle group.
	Raised core.Color
	// Text tiers, from body text to the faintest glyphs.
	Text, TextSecondary, TextMuted, TextSubtle, TextFaint core.Color
	// Accent is the accent fill and accent-colored text; OnAccent is drawn
	// on it.
	Accent, AccentHover, AccentPressed, OnAccent, Focus, Selection core.Color
	Danger, Warning, Success, Info                                 core.Color
	Shadow                                                         core.Color
	// Identity colors tell users, rooms and other kinds apart; OnIdentity is
	// drawn on them.
	Identity   [10]core.Color
	OnIdentity core.Color
	// Backdrop colors the empty chat's illustration.
	Backdrop [6]core.Color
}

// IdentityColor is the identity color for a user or room's color index.
func (r Roles) IdentityColor(idx int) core.Color {
	if idx < 0 {
		idx = -idx
	}
	return r.Identity[idx%len(r.Identity)]
}

// Accent is an accent override and the OKLCH hue it turns the scheme's
// accent to.
type Accent struct {
	ID  config.AccentChoice
	Hue float64
}

// Accents lists the accent overrides, the scheme's own first.
var Accents = []Accent{
	{ID: config.AccentDefault},
	{ID: config.AccentBlue, Hue: 260},
	{ID: config.AccentLavender, Hue: 278},
	{ID: config.AccentMauve, Hue: 305},
	{ID: config.AccentPink, Hue: 340},
	{ID: config.AccentRed, Hue: 18},
	{ID: config.AccentPeach, Hue: 50},
	{ID: config.AccentYellow, Hue: 86},
	{ID: config.AccentGreen, Hue: 145},
	{ID: config.AccentTeal, Hue: 192},
}

// accentColor is the scheme's accent turned to the chosen one. A preset
// takes only its hue, keeping the scheme's lightness and chroma; a color,
// the system's or the user's own, brings its chroma too, keeping only the
// scheme's lightness, so text on it reads as on the scheme's own in both
// appearances.
func accentColor(own core.Color, l Look) core.Color {
	color, follow := l.SystemAccent, l.Accent == config.AccentSystem
	if rgb, ok := l.Accent.Custom(); ok {
		color, follow = core.RGB(rgb), true
	}
	if follow {
		if color == 0 || Chroma(own) == 0 {
			return own
		}
		return core.OKLCHScheme{
			Hue:    float32(Hue(color) - Hue(own)),
			Chroma: float32(Chroma(color)/Chroma(own) - 1),
		}.Map(own)
	}
	for _, a := range Accents {
		if a.ID == l.Accent && l.Accent != config.AccentDefault {
			return core.OKLCHScheme{Hue: float32(a.Hue - Hue(own))}.Map(own)
		}
	}
	return own
}

// MinUIContrast is WCAG's floor for icons and other non-text marks.
const MinUIContrast = 3

// Look is what besides the scheme decides its roles.
type Look struct {
	Contrast config.Contrast
	// HighContrast follows the system's request for stronger contrast: hard
	// backgrounds, and secondary text, glyphs and lines that meet WCAG's
	// floors on the view and on cards.
	HighContrast bool
	Accent       config.AccentChoice
	// SystemAccent is the system's accent color, which AccentSystem
	// follows; 0 where the system reports none.
	SystemAccent core.Color
}

// Derive computes the roles of variant v in look l.
func Derive(v Variant, l Look) Roles {
	contrast := l.Contrast
	if l.HighContrast {
		contrast = config.ContrastHard
	}
	ramp := v.RampFor(contrast)
	text := ramp[Text]
	r := Roles{
		Rail:          ramp[Crust],
		Sidebar:       ramp[Mantle],
		View:          ramp[Base],
		Card:          nsui.Mix(ramp[Base], ramp[Surface0], 1.0/3),
		Popover:       nsui.Mix(ramp[Base], ramp[Surface0], 0.5),
		Field:         nsui.Mix(ramp[Crust], ramp[Mantle], 0.7),
		Fill:          ramp[Surface0],
		FillStrong:    ramp[Surface1],
		FillStronger:  ramp[Surface2],
		Hover:         nsui.Alpha(text, 0.065),
		Active:        nsui.Alpha(text, 0.115),
		Hairline:      nsui.Alpha(text, 0.07),
		Border:        nsui.Alpha(text, 0.095),
		Text:          text,
		TextSecondary: ramp[Subtext1],
		TextMuted:     ramp[Subtext0],
		TextSubtle:    ramp[Overlay1],
		TextFaint:     ramp[Overlay0],
		Accent:        accentColor(ramp[Blue], l),
		Danger:        ramp[Red],
		Warning:       ramp[Yellow],
		Success:       ramp[Green],
		Info:          ramp[Sapphire],
		Shadow:        core.RGBA(0x000000, 0.14),
		Identity: [10]core.Color{
			ramp[Blue], ramp[Sapphire], ramp[Teal], ramp[Green], ramp[Peach],
			ramp[Maroon], ramp[Pink], ramp[Mauve], ramp[Lavender], ramp[Yellow],
		},
		OnIdentity: ramp[Crust],
	}
	if r.View.Dark() {
		r.Shadow = core.RGBA(0x000000, 0.36)
	}
	if l.HighContrast {
		readable := func(c core.Color, least float64) core.Color {
			return Readable(Readable(c, r.View, least), r.Card, least)
		}
		r.TextSecondary = readable(r.TextSecondary, MinTextContrast)
		r.TextMuted = readable(r.TextMuted, MinTextContrast)
		r.TextSubtle = readable(r.TextSubtle, MinUIContrast)
		r.TextFaint = readable(r.TextFaint, MinUIContrast)
		r.Hairline = nsui.Alpha(text, 0.16)
		r.Border = nsui.Alpha(text, 0.22)
	}
	r.OnAccent = OnColor(r.Accent, ramp[Crust], text)
	r.AccentHover = r.OnAccent.Faded(0.08).Over(r.Accent)
	r.AccentPressed = r.OnAccent.Faded(0.12).Over(r.Accent)
	r.Focus = nsui.Alpha(r.Accent, 0.55)
	r.Selection = nsui.Alpha(r.Accent, 0.34)
	r.Raised = raised(r)
	r.Backdrop = [6]core.Color{r.Accent, ramp[Lavender], ramp[Teal], ramp[Mauve], ramp[Sapphire], ramp[Sky]}
	return r
}

// raised is the fill of a toggle group's selected segment, which sits on the
// translucent Active track over a card. Light schemes get a near-white lift
// above the card; dark schemes stack a stronger Text tint over the track,
// eased off until Text keeps MinTextContrast on it.
func raised(r Roles) core.Color {
	if !r.View.Dark() {
		return nsui.Mix(r.Card, core.RGB(0xffffff), 0.75)
	}
	_, _, _, trackAlpha := r.Active.Components()
	track := nsui.Mix(r.Card, r.Text, float32(trackAlpha))
	for a := 0.2; a > 0.08; a -= 0.01 {
		if c := nsui.Mix(track, r.Text, float32(a)); Contrast(c, r.Text) >= MinTextContrast {
			return c
		}
	}
	return nsui.Mix(track, r.Text, 0.08)
}

// Theme is the nsgo theme showing light and dark: its roles, and the ones
// package ui's components read by name, which would otherwise keep nsgo's
// neutral grays and blue accent fill.
func Theme(light, dark Roles) *core.Theme {
	t := core.DefaultTheme()
	t.Radius = 8
	apply := func(dst *core.Palette, r Roles) {
		dst.Background = r.View
		dst.Surface = r.Card
		dst.SurfaceHover = r.Hover
		dst.SurfacePressed = r.Active
		dst.Text = r.Text
		dst.TextMuted = r.TextMuted
		dst.Border = r.Border
		dst.Accent = r.Accent
		dst.AccentHover = r.AccentHover
		dst.AccentPressed = r.AccentPressed
		dst.AccentText = r.OnAccent
		dst.Danger = r.Danger
		dst.Warning = r.Warning
		dst.Success = r.Success
		dst.Selection = r.Selection
		dst.Focus = r.Focus
		dst.Scrollbar = r.TextSubtle
		for name, c := range map[string]core.Color{
			"inset":       r.Hover.Over(r.Card),
			"raised":      r.Raised,
			"field":       r.Field,
			"fieldBorder": r.Border,
			"line":        r.Hairline,
			"faint":       r.TextSubtle,
			"accentFill":  r.Accent,
			"light":       r.Text,
			"onLight":     r.View,
			"track":       r.FillStrong,
			"knob":        core.RGB(0xffffff),
			"code":        r.Text,
			"info":        r.Info,
			"down":        r.Danger,
		} {
			dst.SetColor(name, c)
		}
	}
	apply(&t.Light, light)
	apply(&t.Dark, dark)
	return t
}
