// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/theme"
)

func edgesXY(x, y core.Points) core.Edges {
	return core.Edges{Left: x, Right: x, Top: y, Bottom: y}
}

// BuildThemeFor builds a *core.Theme from the light and dark variants at
// contrast c with an accent override.
func BuildThemeFor(light, dark theme.Variant, c config.Contrast, accent config.AccentChoice) *core.Theme {
	return theme.Theme(theme.Derive(light, c, accent), theme.Derive(dark, c, accent))
}
