// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

// Keep the reads lazy so the consuming widget tracks theme and font changes.
type uiEnv struct {
	Roles             func() theme.Roles
	OverlayFontFamily func() string
}

var uiEnvKey = core.NewKey("crychic.ui-env", uiEnv{})

func provideUIEnv(cx *core.Scope, env uiEnv) {
	uiEnvKey.Provide(cx, env)
}

func uiEnvFor(cx *core.Scope) uiEnv {
	if cx == nil {
		return uiEnv{}
	}
	return uiEnvKey.Use(cx)
}

func uiRoles(cx *core.Scope) theme.Roles {
	if roles := uiEnvFor(cx).Roles; roles != nil {
		return roles()
	}
	dark := cx == nil || cx.Dark()
	return RolesFor(theme.Builtin.Lookup("", dark), theme.Look{})
}

// For custom palette entries keyed by role name, keep the token deferred
// without subscribing the widget builder. Standalone scopes can lack the entry.
func uiNamedColor(cx *core.Scope, slot theme.RoleSlot) core.Color {
	if cx != nil {
		name := theme.RoleSlotName(slot)
		if _, ok := core.Untracked(cx, cx.Palette).Colors[name]; ok {
			return core.ThemeColor(name)
		}
	}
	return uiRoles(cx).Color(slot)
}

func uiOverlayFontFamily(cx *core.Scope) string {
	if family := uiEnvFor(cx).OverlayFontFamily; family != nil {
		return family()
	}
	return ""
}
