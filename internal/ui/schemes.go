// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"crychic/internal/config"
	"crychic/internal/theme"
)

type paletteKey struct {
	variant  string
	contrast config.Contrast
	accent   config.AccentChoice
}

var (
	paletteCacheMu sync.RWMutex
	paletteCache   = make(map[paletteKey]Palette)
)

// PaletteFor returns the resolved, cached Palette of variant v at contrast c
// with an optional accent override.
func PaletteFor(v theme.Variant, c config.Contrast, accent config.AccentChoice) Palette {
	key := paletteKey{variant: v.ID, contrast: c, accent: accent}

	paletteCacheMu.RLock()
	if p, ok := paletteCache[key]; ok {
		paletteCacheMu.RUnlock()
		return p
	}
	paletteCacheMu.RUnlock()

	p := paletteOf(v.RampFor(c), theme.Derive(v, c, accent))

	paletteCacheMu.Lock()
	paletteCache[key] = p
	paletteCacheMu.Unlock()
	return p
}
