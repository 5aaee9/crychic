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
	Fill          core.Color
	FillStrong    core.Color
	FillStronger  core.Color
	TextFaint     core.Color
	TextSubtle    core.Color
	TextMuted     core.Color
	TextSecondary core.Color
	Text          core.Color

	Blue   core.Color
	Green  core.Color
	Yellow core.Color
	Red    core.Color
	Info   core.Color

	Rail        core.Color
	Sidebar     core.Color
	View        core.Color
	Card        core.Color
	Popover     core.Color
	Field       core.Color
	Hover       core.Color
	Active      core.Color
	AccentFG    core.Color
	AccentHover core.Color
	Hairline    core.Color
	Border      core.Color
	FocusRing   core.Color
	SelectionBG core.Color
	Shadow      core.Color
	Raised      core.Color

	Users      [10]core.Color
	OnIdentity core.Color
	Backdrop   [6]core.Color
}

// paletteOf lays out roles as a Palette.
func paletteOf(r theme.Roles) Palette {
	return Palette{
		Fill:          r.Fill,
		FillStrong:    r.FillStrong,
		FillStronger:  r.FillStronger,
		TextFaint:     r.TextFaint,
		TextSubtle:    r.TextSubtle,
		TextMuted:     r.TextMuted,
		TextSecondary: r.TextSecondary,
		Text:          r.Text,
		Blue:          r.Accent,
		Green:         r.Success,
		Yellow:        r.Warning,
		Red:           r.Danger,
		Info:          r.Info,
		Rail:          r.Rail,
		Sidebar:       r.Sidebar,
		View:          r.View,
		Card:          r.Card,
		Popover:       r.Popover,
		Field:         r.Field,
		Hover:         r.Hover,
		Active:        r.Active,
		AccentFG:      r.OnAccent,
		AccentHover:   r.AccentHover,
		Hairline:      r.Hairline,
		Border:        r.Border,
		FocusRing:     r.Focus,
		SelectionBG:   r.Selection,
		Shadow:        r.Shadow,
		Raised:        r.Raised,
		Users:         r.Identity,
		OnIdentity:    r.OnIdentity,
		Backdrop:      r.Backdrop,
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
