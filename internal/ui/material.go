// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/internal/config"
)

func (a *App) allowsTransparency(cx *core.Scope) bool {
	env := cx.Env()
	return !env.Simulated() && !env.IncreaseContrast() && !env.ReduceTransparency() &&
		(a.contrast == nil || a.contrast.Get() != config.ContrastHard)
}

func (a *App) useNavigationGlass(cx *core.Scope) bool {
	env := cx.Env()
	switch env.OS() {
	case core.OSIOS, core.OSMacOS:
		return env.OSVersion().AtLeast(26, 0) && a.allowsTransparency(cx)
	}
	return false
}

func (a *App) floatingToolbarStyle(cx *core.Scope, st core.Style) core.Style {
	if !a.useNavigationGlass(cx) {
		return st
	}
	st.GlassEffect = core.GlassRegular
	st.Background = core.Transparent
	// Keep the border's layout space when changing the material.
	st.BorderColor = core.Transparent
	st.Shadows = nil
	return st
}

func (a *App) floatingNavigationStyle(cx *core.Scope, st core.Style) core.Style {
	st = a.floatingToolbarStyle(cx, st)
	if st.GlassEffect == core.GlassRegular {
		st.GlassInteractive = true
		st.Hover, st.Active = nil, nil
		st.Color = a.roles().Text
	}
	return st
}

func (a *App) workspaceMaterial(cx *core.Scope) desktop.WindowMaterial {
	var material desktop.WindowMaterial
	switch cx.Env().OS() {
	case core.OSMacOS:
		material = desktop.WindowMaterialSidebar
	case core.OSWindows:
		material = desktop.WindowMaterialMica
	default:
		return desktop.WindowMaterialNone
	}
	if !a.allowsTransparency(cx) || a.isSinglePane() || !a.workspaceShown() || a.addingAccount.Get() {
		return desktop.WindowMaterialNone
	}
	return material
}

func (a *App) bindWorkspaceMaterial(cx *core.Scope) {
	if os := cx.Env().OS(); os != core.OSMacOS && os != core.OSWindows {
		return
	}
	want := core.NewMemo(cx, func() desktop.WindowMaterial { return a.workspaceMaterial(cx) })
	cx.Effect(func() { desktop.SetWindowMaterial(cx, want.Get()) })
}

// The system may decline the request. Keep both layers opaque until the
// compositor actually supplies a backdrop.
func (a *App) showsWorkspaceMaterial(cx *core.Scope) bool {
	return desktop.ShowsMaterial(cx) && a.workspaceMaterial(cx) != desktop.WindowMaterialNone
}

func (a *App) sidebarBackground(cx *core.Scope) core.Color {
	bg := a.roles().Sidebar
	if a.showsWorkspaceMaterial(cx) {
		return bg.Faded(0.8)
	}
	return bg
}
