// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"crychic/internal/config"
	"crychic/internal/theme"
)

type rolesKey struct {
	variant  string
	contrast config.Contrast
	accent   config.AccentChoice
}

var (
	rolesCacheMu sync.RWMutex
	rolesCache   = make(map[rolesKey]theme.Roles)
)

// RolesFor returns the cached roles of variant v at contrast c with an
// accent override; StyleFuncs read them on every rebuild.
func RolesFor(v theme.Variant, c config.Contrast, accent config.AccentChoice) theme.Roles {
	key := rolesKey{variant: v.ID, contrast: c, accent: accent}

	rolesCacheMu.RLock()
	r, ok := rolesCache[key]
	rolesCacheMu.RUnlock()
	if ok {
		return r
	}

	r = theme.Derive(v, c, accent)
	rolesCacheMu.Lock()
	rolesCache[key] = r
	rolesCacheMu.Unlock()
	return r
}
