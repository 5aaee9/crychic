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

func paletteFor(cx *core.Scope) core.Palette {
	if cx == nil {
		return core.DefaultTheme().Dark
	}
	return cx.Palette()
}

// palette returns the active core.Palette for cx, falling back to the app's
// root scope when cx is nil.
func (a *App) palette(cx *core.Scope) core.Palette {
	if cx == nil && a != nil {
		a.scopeMu.RLock()
		cx = a.rootCx
		a.scopeMu.RUnlock()
	}
	return paletteFor(cx)
}
