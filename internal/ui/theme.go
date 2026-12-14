// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/theme"
)

// Palette holds Catppuccin colors mapped to Libadwaita semantic roles.
type Palette struct {
	// Catppuccin base ramp
	Crust    core.Color
	Mantle   core.Color
	Base     core.Color
	Surface0 core.Color
	Surface1 core.Color
	Surface2 core.Color
	Overlay0 core.Color
	Overlay1 core.Color
	Subtext0 core.Color
	Subtext1 core.Color
	Text     core.Color

	// Catppuccin accents
	Blue     core.Color
	Sapphire core.Color
	Sky      core.Color
	Teal     core.Color
	Green    core.Color
	Yellow   core.Color
	Peach    core.Color
	Maroon   core.Color
	Red      core.Color
	Pink     core.Color
	Mauve    core.Color
	Lavender core.Color

	// Libadwaita semantic surfaces
	RailBG      core.Color
	SidebarBG   core.Color
	ViewBG      core.Color
	CardBG      core.Color
	PopoverBG   core.Color
	EntryBG     core.Color
	HoverBG     core.Color
	ActiveBG    core.Color
	AccentFG    core.Color
	Hairline    core.Color
	CardBorder  core.Color
	FocusRing   core.Color
	SelectionBG core.Color
	ShadowColor core.Color

	// Raised is the selected segment of a toggle group.
	Raised core.Color

	// Deterministic 10-color user/room palette
	Users [10]core.Color
}

// paletteOf lays out ramp and the roles derived from it as a Palette.
func paletteOf(ramp theme.Ramp, r theme.Roles) Palette {
	return Palette{
		Crust:       ramp[theme.Crust],
		Mantle:      ramp[theme.Mantle],
		Base:        ramp[theme.Base],
		Surface0:    r.Fill,
		Surface1:    r.FillStrong,
		Surface2:    r.FillStronger,
		Overlay0:    r.TextFaint,
		Overlay1:    r.TextSubtle,
		Subtext0:    r.TextMuted,
		Subtext1:    r.TextSecondary,
		Text:        r.Text,
		Blue:        r.Accent,
		Sapphire:    ramp[theme.Sapphire],
		Sky:         ramp[theme.Sky],
		Teal:        ramp[theme.Teal],
		Green:       r.Success,
		Yellow:      r.Warning,
		Peach:       ramp[theme.Peach],
		Maroon:      ramp[theme.Maroon],
		Red:         r.Danger,
		Pink:        ramp[theme.Pink],
		Mauve:       ramp[theme.Mauve],
		Lavender:    ramp[theme.Lavender],
		RailBG:      r.Rail,
		SidebarBG:   r.Sidebar,
		ViewBG:      r.View,
		CardBG:      r.Card,
		PopoverBG:   r.Popover,
		EntryBG:     r.Field,
		HoverBG:     r.Hover,
		ActiveBG:    r.Active,
		AccentFG:    r.OnAccent,
		Hairline:    r.Hairline,
		CardBorder:  r.Border,
		FocusRing:   r.Focus,
		SelectionBG: r.Selection,
		ShadowColor: r.Shadow,
		Raised:      r.Raised,
		Users:       r.Identity,
	}
}

// UserColor returns a deterministic Catppuccin accent color for a user or room.
func (p Palette) UserColor(idx int) core.Color {
	if idx < 0 {
		idx = -idx
	}
	return p.Users[idx%len(p.Users)]
}

func edgesXY(x, y core.Points) core.Edges {
	return core.Edges{Left: x, Right: x, Top: y, Bottom: y}
}

// BuildThemeFor builds a *core.Theme from the light and dark variants at
// contrast c with an accent override.
func BuildThemeFor(light, dark theme.Variant, c config.Contrast, accent config.AccentChoice) *core.Theme {
	return theme.Theme(theme.Derive(light, c, accent), theme.Derive(dark, c, accent))
}
