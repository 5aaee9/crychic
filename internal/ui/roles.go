// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"crychic/internal/theme"
)

type rolesKey struct {
	variant string
	look    theme.Look
}

var (
	rolesCacheMu sync.RWMutex
	rolesCache   = make(map[rolesKey]theme.Roles)
)

// RolesFor returns the cached roles of variant v in look l; StyleFuncs read
// them on every rebuild.
func RolesFor(v theme.Variant, l theme.Look) theme.Roles {
	key := rolesKey{variant: v.ID, look: l}

	rolesCacheMu.RLock()
	r, ok := rolesCache[key]
	rolesCacheMu.RUnlock()
	if ok {
		return r
	}

	r = theme.Derive(v, l)
	rolesCacheMu.Lock()
	rolesCache[key] = r
	rolesCacheMu.Unlock()
	return r
}
