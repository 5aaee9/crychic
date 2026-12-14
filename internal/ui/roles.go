// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"crychic/internal/theme"
)

type rolesKey struct {
	// An imported scheme keeps its ID when imported again with new colors.
	variant string
	ramp    theme.Ramp
	look    theme.Look
}

const maxCachedRoles = 512

var (
	rolesCacheMu sync.RWMutex
	rolesCache   = make(map[rolesKey]theme.Roles)
)

// RolesFor returns the cached roles of variant v in look l, for previews of
// schemes and accents other than the one shown.
func RolesFor(v theme.Variant, l theme.Look) theme.Roles {
	key := rolesKey{variant: v.ID, ramp: v.Ramp, look: l}

	rolesCacheMu.RLock()
	r, ok := rolesCache[key]
	rolesCacheMu.RUnlock()
	if ok {
		return r
	}

	r = theme.Derive(v, l)
	rolesCacheMu.Lock()
	// Dragging a custom accent derives a new look per frame.
	if len(rolesCache) >= maxCachedRoles {
		clear(rolesCache)
	}
	rolesCache[key] = r
	rolesCacheMu.Unlock()
	return r
}
