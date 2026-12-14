// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/theme"
)

// Palette holds the scheme's colors under the names the UI used before
// theme.Roles; it goes once every reader uses Roles.
type Palette struct {
	Surface0 core.Color
	Surface1 core.Color
	Surface2 core.Color
	Overlay0 core.Color
	Overlay1 core.Color
	Subtext0 core.Color
	Subtext1 core.Color
	Text     core.Color

	Blue   core.Color
	Green  core.Color
	Yellow core.Color
	Red    core.Color
	Info   core.Color

	RailBG      core.Color
	SidebarBG   core.Color
	ViewBG      core.Color
	CardBG      core.Color
	PopoverBG   core.Color
	EntryBG     core.Color
	HoverBG     core.Color
	ActiveBG    core.Color
	AccentFG    core.Color
	AccentHover core.Color
	Hairline    core.Color
	CardBorder  core.Color
	FocusRing   core.Color
	SelectionBG core.Color
	ShadowColor core.Color
	Raised      core.Color

	Users      [10]core.Color
	OnIdentity core.Color
	Backdrop   [6]core.Color
}

// paletteOf lays out roles as a Palette.
func paletteOf(r theme.Roles) Palette {
	return Palette{
		Surface0:    r.Fill,
		Surface1:    r.FillStrong,
		Surface2:    r.FillStronger,
		Overlay0:    r.TextFaint,
		Overlay1:    r.TextSubtle,
		Subtext0:    r.TextMuted,
		Subtext1:    r.TextSecondary,
		Text:        r.Text,
		Blue:        r.Accent,
		Green:       r.Success,
		Yellow:      r.Warning,
		Red:         r.Danger,
		Info:        r.Info,
		RailBG:      r.Rail,
		SidebarBG:   r.Sidebar,
		ViewBG:      r.View,
		CardBG:      r.Card,
		PopoverBG:   r.Popover,
		EntryBG:     r.Field,
		HoverBG:     r.Hover,
		ActiveBG:    r.Active,
		AccentFG:    r.OnAccent,
		AccentHover: r.AccentHover,
		Hairline:    r.Hairline,
		CardBorder:  r.Border,
		FocusRing:   r.Focus,
		SelectionBG: r.Selection,
		ShadowColor: r.Shadow,
		Raised:      r.Raised,
		Users:       r.Identity,
		OnIdentity:  r.OnIdentity,
		Backdrop:    r.Backdrop,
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
