// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	desktoplocales "github.com/nsgo-dev/nsgo/desktop/locales"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic/internal/locales"
)

// installApplicationMenu adds the standard macOS Settings entry. NSGo's
// application menu replaces the default, so retain its native roles and
// update check. During startup (including a blocked downgrade), leave the
// default menu in place rather than opening settings on an unready app.
func (a *App) installApplicationMenu(cx *core.Scope) {
	if cx.Env().OS() != core.OSMacOS {
		return
	}
	checkUpdates := core.NewMemo(cx, func() bool { return updater.CapabilityOf(cx).Channels })
	cx.Effect(func() {
		if a.startupState.Get() != "ready" {
			desktop.SetApplicationMenu(cx, nil)
			return
		}
		desktop.SetApplicationMenu(cx, macOSApplicationMenu(cx, checkUpdates.Get(), func() {
			if w := desktop.MainWindow(cx); w != nil {
				w.Focus()
			}
			if !a.settingsOpen.GetUntracked() {
				a.openSettings()
			}
		}, func() { updater.Check(cx) }))
	})
}

func macOSApplicationMenu(cx *core.Scope, checkUpdates bool, openSettings, checkForUpdates func()) []desktop.MenuItem {
	app := []desktop.MenuItem{
		{Role: desktop.MenuAbout},
		{Separator: true},
		{Label: locales.GlobalSearchSettings(cx) + "…", Shortcut: "mod+,", OnSelect: openSettings},
	}
	if checkUpdates {
		app = append(app, desktop.MenuItem{Label: desktoplocales.CheckForUpdates(cx), OnSelect: checkForUpdates})
	}
	app = append(app,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuServices},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuHide},
		desktop.MenuItem{Role: desktop.MenuHideOthers},
		desktop.MenuItem{Role: desktop.MenuShowAll},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuQuit},
	)
	return []desktop.MenuItem{
		{Label: locales.AppName(cx), Items: app},
		{Label: desktoplocales.Edit(cx), Items: []desktop.MenuItem{
			{Role: desktop.MenuUndo},
			{Role: desktop.MenuRedo},
			{Separator: true},
			{Role: desktop.MenuCut},
			{Role: desktop.MenuCopy},
			{Role: desktop.MenuPaste},
			{Role: desktop.MenuSelectAll},
		}},
		{Role: desktop.MenuWindowMenu, Items: []desktop.MenuItem{
			{Role: desktop.MenuZoom},
			{Separator: true},
			{Role: desktop.MenuBringAllToFront},
		}},
	}
}
