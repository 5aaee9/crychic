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

// RoleSlot identifies a color field in Roles that a scheme can override.
type RoleSlot int

const (
	RoleRail RoleSlot = iota
	RoleSidebar
	RoleView
	RoleCard
	RolePopover
	RoleField
	RoleFill
	RoleFillStrong
	RoleFillStronger
	RoleHover
	RoleActive
	RoleHairline
	RoleBorder
	RoleRaised
	RoleText
	RoleTextSecondary
	RoleTextMuted
	RoleTextSubtle
	RoleTextFaint
	RoleAccent
	RoleAccentHover
	RoleAccentPressed
	RoleOnAccent
	RoleFocus
	RoleSelection
	RoleDanger
	RoleWarning
	RoleSuccess
	RoleInfo
	RoleShadow
	RoleOnIdentity
	RoleIdentity0
	RoleIdentity1
	RoleIdentity2
	RoleIdentity3
	RoleIdentity4
	RoleIdentity5
	RoleIdentity6
	RoleIdentity7
	RoleIdentity8
	RoleIdentity9
	RoleBackdrop0
	RoleBackdrop1
	RoleBackdrop2
	RoleBackdrop3
	RoleBackdrop4
	RoleBackdrop5
	roleSlotCount
)

type roleSpec struct {
	name string
	ptr  func(*Roles) *core.Color
}

var roleSpecs = [roleSlotCount]roleSpec{
	RoleRail:          {"rail", func(r *Roles) *core.Color { return &r.Rail }},
	RoleSidebar:       {"sidebar", func(r *Roles) *core.Color { return &r.Sidebar }},
	RoleView:          {"view", func(r *Roles) *core.Color { return &r.View }},
	RoleCard:          {"card", func(r *Roles) *core.Color { return &r.Card }},
	RolePopover:       {"popover", func(r *Roles) *core.Color { return &r.Popover }},
	RoleField:         {"field", func(r *Roles) *core.Color { return &r.Field }},
	RoleFill:          {"fill", func(r *Roles) *core.Color { return &r.Fill }},
	RoleFillStrong:    {"fill_strong", func(r *Roles) *core.Color { return &r.FillStrong }},
	RoleFillStronger:  {"fill_stronger", func(r *Roles) *core.Color { return &r.FillStronger }},
	RoleHover:         {"hover", func(r *Roles) *core.Color { return &r.Hover }},
	RoleActive:        {"active", func(r *Roles) *core.Color { return &r.Active }},
	RoleHairline:      {"hairline", func(r *Roles) *core.Color { return &r.Hairline }},
	RoleBorder:        {"border", func(r *Roles) *core.Color { return &r.Border }},
	RoleRaised:        {"raised", func(r *Roles) *core.Color { return &r.Raised }},
	RoleText:          {"text", func(r *Roles) *core.Color { return &r.Text }},
	RoleTextSecondary: {"text_secondary", func(r *Roles) *core.Color { return &r.TextSecondary }},
	RoleTextMuted:     {"text_muted", func(r *Roles) *core.Color { return &r.TextMuted }},
	RoleTextSubtle:    {"text_subtle", func(r *Roles) *core.Color { return &r.TextSubtle }},
	RoleTextFaint:     {"text_faint", func(r *Roles) *core.Color { return &r.TextFaint }},
	RoleAccent:        {"accent", func(r *Roles) *core.Color { return &r.Accent }},
	RoleAccentHover:   {"accent_hover", func(r *Roles) *core.Color { return &r.AccentHover }},
	RoleAccentPressed: {"accent_pressed", func(r *Roles) *core.Color { return &r.AccentPressed }},
	RoleOnAccent:      {"on_accent", func(r *Roles) *core.Color { return &r.OnAccent }},
	RoleFocus:         {"focus", func(r *Roles) *core.Color { return &r.Focus }},
	RoleSelection:     {"selection", func(r *Roles) *core.Color { return &r.Selection }},
	RoleDanger:        {"danger", func(r *Roles) *core.Color { return &r.Danger }},
	RoleWarning:       {"warning", func(r *Roles) *core.Color { return &r.Warning }},
	RoleSuccess:       {"success", func(r *Roles) *core.Color { return &r.Success }},
	RoleInfo:          {"info", func(r *Roles) *core.Color { return &r.Info }},
	RoleShadow:        {"shadow", func(r *Roles) *core.Color { return &r.Shadow }},
	RoleOnIdentity:    {"on_identity", func(r *Roles) *core.Color { return &r.OnIdentity }},
	RoleIdentity0:     {"identity_0", func(r *Roles) *core.Color { return &r.Identity[0] }},
	RoleIdentity1:     {"identity_1", func(r *Roles) *core.Color { return &r.Identity[1] }},
	RoleIdentity2:     {"identity_2", func(r *Roles) *core.Color { return &r.Identity[2] }},
	RoleIdentity3:     {"identity_3", func(r *Roles) *core.Color { return &r.Identity[3] }},
	RoleIdentity4:     {"identity_4", func(r *Roles) *core.Color { return &r.Identity[4] }},
	RoleIdentity5:     {"identity_5", func(r *Roles) *core.Color { return &r.Identity[5] }},
	RoleIdentity6:     {"identity_6", func(r *Roles) *core.Color { return &r.Identity[6] }},
	RoleIdentity7:     {"identity_7", func(r *Roles) *core.Color { return &r.Identity[7] }},
	RoleIdentity8:     {"identity_8", func(r *Roles) *core.Color { return &r.Identity[8] }},
	RoleIdentity9:     {"identity_9", func(r *Roles) *core.Color { return &r.Identity[9] }},
	RoleBackdrop0:     {"backdrop_0", func(r *Roles) *core.Color { return &r.Backdrop[0] }},
	RoleBackdrop1:     {"backdrop_1", func(r *Roles) *core.Color { return &r.Backdrop[1] }},
	RoleBackdrop2:     {"backdrop_2", func(r *Roles) *core.Color { return &r.Backdrop[2] }},
	RoleBackdrop3:     {"backdrop_3", func(r *Roles) *core.Color { return &r.Backdrop[3] }},
	RoleBackdrop4:     {"backdrop_4", func(r *Roles) *core.Color { return &r.Backdrop[4] }},
	RoleBackdrop5:     {"backdrop_5", func(r *Roles) *core.Color { return &r.Backdrop[5] }},
}

// RoleOverrides holds explicit per-role color overrides on top of Derive.
// Using fixed arrays keeps it value-comparable for UI role caching.
type RoleOverrides struct {
	has    [roleSlotCount]bool
	colors [roleSlotCount]core.Color
}

// Set marks s as overridden with color c.
func (o *RoleOverrides) Set(s RoleSlot, c core.Color) {
	if s < 0 || s >= roleSlotCount {
		return
	}
	o.has[s] = true
	o.colors[s] = c
}

// Get returns the overridden color for s, if set.
func (o RoleOverrides) Get(s RoleSlot) (core.Color, bool) {
	if s < 0 || s >= roleSlotCount || !o.has[s] {
		return 0, false
	}
	return o.colors[s], true
}

// Any reports whether any role override is set.
func (o RoleOverrides) Any() bool {
	for _, ok := range o.has {
		if ok {
			return true
		}
	}
	return false
}

// RoleSlotByName looks up a RoleSlot by its YAML key name.
func RoleSlotByName(name string) (RoleSlot, bool) {
	for s, spec := range roleSpecs {
		if spec.name == name {
			return RoleSlot(s), true
		}
	}
	return 0, false
}

// RoleSlotName returns the YAML key name for s.
func RoleSlotName(s RoleSlot) string {
	if s < 0 || s >= roleSlotCount {
		return ""
	}
	return roleSpecs[s].name
}

func (o RoleOverrides) applyRange(r *Roles, slots ...RoleSlot) {
	for _, s := range slots {
		if o.has[s] {
			*roleSpecs[s].ptr(r) = o.colors[s]
		}
	}
}

// Color returns the color for s in r, or 0 when s is out of range.
func (r Roles) Color(s RoleSlot) core.Color {
	if s < 0 || s >= roleSlotCount {
		return 0
	}
	return *roleSpecs[s].ptr(&r)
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
	o := v.Overrides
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
		Text:          ramp[Text],
		TextSecondary: ramp[Subtext1],
		TextMuted:     ramp[Subtext0],
		TextSubtle:    ramp[Overlay1],
		TextFaint:     ramp[Overlay0],
		Danger:        ramp[Red],
		Warning:       ramp[Yellow],
		Success:       ramp[Green],
		Info:          ramp[Sapphire],
		Identity: [10]core.Color{
			ramp[Blue], ramp[Sapphire], ramp[Teal], ramp[Green], ramp[Peach],
			ramp[Maroon], ramp[Pink], ramp[Mauve], ramp[Lavender], ramp[Yellow],
		},
		OnIdentity: ramp[Crust],
	}
	o.applyRange(&r,
		RoleRail, RoleSidebar, RoleView, RoleCard, RolePopover, RoleField,
		RoleFill, RoleFillStrong, RoleFillStronger,
		RoleText, RoleTextSecondary, RoleTextMuted, RoleTextSubtle, RoleTextFaint,
		RoleDanger, RoleWarning, RoleSuccess, RoleInfo, RoleOnIdentity,
		RoleIdentity0, RoleIdentity1, RoleIdentity2, RoleIdentity3, RoleIdentity4,
		RoleIdentity5, RoleIdentity6, RoleIdentity7, RoleIdentity8, RoleIdentity9,
	)

	ownAccent := ramp[Blue]
	if c, ok := o.Get(RoleAccent); ok {
		ownAccent = c
	}
	r.Accent = accentColor(ownAccent, l)

	r.Shadow = core.RGBA(0x000000, 0.14)
	if r.View.Dark() {
		r.Shadow = core.RGBA(0x000000, 0.36)
	}
	o.applyRange(&r, RoleShadow)

	text := r.Text
	r.Hover = nsui.Alpha(text, 0.065)
	r.Active = nsui.Alpha(text, 0.115)
	r.Hairline = nsui.Alpha(text, 0.07)
	r.Border = nsui.Alpha(text, 0.095)
	o.applyRange(&r, RoleHover, RoleActive, RoleHairline, RoleBorder)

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
	o.applyRange(&r,
		RoleOnAccent, RoleAccentHover, RoleAccentPressed, RoleFocus, RoleSelection, RoleRaised,
		RoleBackdrop0, RoleBackdrop1, RoleBackdrop2, RoleBackdrop3, RoleBackdrop4, RoleBackdrop5,
	)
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

// These deferred colors follow the active subtree palette. Use Roles for
// calculations that need concrete colors.
var (
	ColorRail          = core.ThemeColor("rail")
	ColorSidebar       = core.ThemeColor("sidebar")
	ColorView          = core.ColorBackground
	ColorCard          = core.ColorSurface
	ColorPopover       = core.ThemeColor("popover")
	ColorField         = core.ThemeColor("field")
	ColorFill          = core.ThemeColor("fill")
	ColorFillStrong    = core.ThemeColor("track")
	ColorFillStronger  = core.ThemeColor("fill_stronger")
	ColorHover         = core.ColorSurfaceHover
	ColorActive        = core.ColorSurfacePressed
	ColorHairline      = core.ThemeColor("line")
	ColorBorder        = core.ColorBorder
	ColorRaised        = core.ThemeColor("raised")
	ColorText          = core.ColorText
	ColorTextSecondary = core.ThemeColor("text_secondary")
	ColorTextMuted     = core.ColorTextMuted
	ColorTextSubtle    = core.ColorScrollbar
	ColorTextFaint     = core.ThemeColor("text_faint")
	ColorAccent        = core.ColorAccent
	ColorAccentHover   = core.ColorAccentHover
	ColorAccentPressed = core.ColorAccentPressed
	ColorOnAccent      = core.ColorAccentText
	ColorFocus         = core.ColorFocus
	ColorSelection     = core.ColorSelection
	ColorDanger        = core.ColorDanger
	ColorWarning       = core.ColorWarning
	ColorSuccess       = core.ColorSuccess
	ColorInfo          = core.ThemeColor("info")
	ColorShadow        = core.ThemeColor("shadow")
	ColorOnIdentity    = core.ThemeColor("on_identity")
	ColorInset         = core.ThemeColor("inset")
	ColorKnob          = core.ThemeColor("knob")
)

// PaletteBridge maps a RoleSlot onto a core.Palette field and/or named
// core.Palette.Colors entries read by nsgo components.
type PaletteBridge struct {
	Slot   RoleSlot
	Field  func(*core.Palette) *core.Color
	Colors []string
}

// PaletteBridges lists every RoleSlot bridged into core.Palette by Theme.
var PaletteBridges = []PaletteBridge{
	{Slot: RoleView, Field: func(p *core.Palette) *core.Color { return &p.Background }, Colors: []string{"onLight"}},
	{Slot: RoleCard, Field: func(p *core.Palette) *core.Color { return &p.Surface }},
	{Slot: RoleHover, Field: func(p *core.Palette) *core.Color { return &p.SurfaceHover }},
	{Slot: RoleActive, Field: func(p *core.Palette) *core.Color { return &p.SurfacePressed }},
	{Slot: RoleText, Field: func(p *core.Palette) *core.Color { return &p.Text }, Colors: []string{"light", "code"}},
	{Slot: RoleTextMuted, Field: func(p *core.Palette) *core.Color { return &p.TextMuted }},
	{Slot: RoleBorder, Field: func(p *core.Palette) *core.Color { return &p.Border }, Colors: []string{"fieldBorder"}},
	{Slot: RoleAccent, Field: func(p *core.Palette) *core.Color { return &p.Accent }, Colors: []string{"accentFill"}},
	{Slot: RoleAccentHover, Field: func(p *core.Palette) *core.Color { return &p.AccentHover }},
	{Slot: RoleAccentPressed, Field: func(p *core.Palette) *core.Color { return &p.AccentPressed }},
	{Slot: RoleOnAccent, Field: func(p *core.Palette) *core.Color { return &p.AccentText }},
	{Slot: RoleDanger, Field: func(p *core.Palette) *core.Color { return &p.Danger }, Colors: []string{"down"}},
	{Slot: RoleWarning, Field: func(p *core.Palette) *core.Color { return &p.Warning }},
	{Slot: RoleSuccess, Field: func(p *core.Palette) *core.Color { return &p.Success }},
	{Slot: RoleSelection, Field: func(p *core.Palette) *core.Color { return &p.Selection }},
	{Slot: RoleFocus, Field: func(p *core.Palette) *core.Color { return &p.Focus }},
	{Slot: RoleTextSubtle, Field: func(p *core.Palette) *core.Color { return &p.Scrollbar }, Colors: []string{"faint"}},
	{Slot: RoleRaised, Colors: []string{"raised"}},
	{Slot: RoleField, Colors: []string{"field"}},
	{Slot: RoleHairline, Colors: []string{"line"}},
	{Slot: RoleFillStrong, Colors: []string{"track"}},
	{Slot: RoleInfo, Colors: []string{"info"}},
	{Slot: RoleRail, Colors: []string{"rail"}},
	{Slot: RoleSidebar, Colors: []string{"sidebar"}},
	{Slot: RolePopover, Colors: []string{"popover"}},
	{Slot: RoleFill, Colors: []string{"fill"}},
	{Slot: RoleFillStronger, Colors: []string{"fill_stronger"}},
	{Slot: RoleTextSecondary, Colors: []string{"text_secondary"}},
	{Slot: RoleTextFaint, Colors: []string{"text_faint"}},
	{Slot: RoleShadow, Colors: []string{"shadow"}},
	{Slot: RoleOnIdentity, Colors: []string{"on_identity"}},
}

type paletteNamedColor struct {
	name  string
	color func(Roles) core.Color
}

var paletteNamedColors = []paletteNamedColor{
	{name: "inset", color: func(r Roles) core.Color { return r.Hover.Over(r.Card) }},
	{name: "knob", color: func(Roles) core.Color { return core.RGB(0xffffff) }},
}

func applyPalette(dst *core.Palette, r Roles) {
	for _, b := range PaletteBridges {
		c := r.Color(b.Slot)
		if b.Field != nil {
			*b.Field(dst) = c
		}
		for _, name := range b.Colors {
			dst.SetColor(name, c)
		}
	}
	for _, extra := range paletteNamedColors {
		dst.SetColor(extra.name, extra.color(r))
	}
}

// Theme is the nsgo theme showing light and dark: its roles, and the ones
// package ui's components read by name, which would otherwise keep nsgo's
// neutral grays and blue accent fill.
func Theme(light, dark Roles) *core.Theme {
	t := core.DefaultTheme()
	t.Radius = 8
	applyPalette(&t.Light, light)
	applyPalette(&t.Dark, dark)
	return t
}
