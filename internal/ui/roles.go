// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

type tailKey struct {
	n      uint8
	colors [26]core.Color
}

func makeTailKey(tail []core.Color) tailKey {
	var k tailKey
	n := min(len(tail), len(k.colors))
	k.n = uint8(n)
	copy(k.colors[:], tail[:n])
	return k
}

type rolesKey struct {
	// An imported scheme keeps its ID when imported again with new colors.
	variant   string
	ramp      theme.Ramp
	soft      tailKey
	hard      tailKey
	overrides theme.RoleOverrides
	look      theme.Look
}

const maxCachedRoles = 512

var (
	rolesCacheMu sync.RWMutex
	rolesCache   = make(map[rolesKey]theme.Roles)
)

// RolesFor returns the cached roles of variant v in look l, for previews of
// schemes and accents other than the one shown.
func RolesFor(v theme.Variant, l theme.Look) theme.Roles {
	key := rolesKey{
		variant:   v.ID,
		ramp:      v.Ramp,
		soft:      makeTailKey(v.Soft),
		hard:      makeTailKey(v.Hard),
		overrides: v.Overrides,
		look:      l,
	}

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
