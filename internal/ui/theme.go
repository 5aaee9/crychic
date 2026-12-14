// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

func edgesXY(x, y core.Points) core.Edges {
	return core.Edges{Left: x, Right: x, Top: y, Bottom: y}
}

// BuildThemeFor builds a *core.Theme from the light and dark variants in look l.
func BuildThemeFor(light, dark theme.Variant, l theme.Look) *core.Theme {
	return theme.Theme(theme.Derive(light, l), theme.Derive(dark, l))
}
