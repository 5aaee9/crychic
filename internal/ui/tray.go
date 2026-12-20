// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/assets"
	"crychic/internal/locales"
)

// InstallTray adds the tray icon and, while the icon shows, hides the main
// window to it on close instead of quitting.
func (a *App) InstallTray(cx *core.Scope) {
	mainWindow := desktop.MainWindow(cx)
	opts := desktop.TrayOptions{
		Tooltip: locales.AppName(cx),
		OnClick: func() {
			if mainWindow == nil || mainWindow.Closed() {
				return
			}
			if mainWindow.Visible() && cx.Env().Lifecycle() != core.LifecycleBackground {
				mainWindow.Hide()
			} else {
				mainWindow.Focus()
			}
		},
		Menu: func() []desktop.MenuItem {
			if a.IsStartupDowngraded() {
				return []desktop.MenuItem{
					{Label: locales.TrayShowApp(cx), OnSelect: mainWindow.Focus},
					{Separator: true},
					{Label: locales.TrayQuit(cx), Role: desktop.MenuQuit},
				}
			}
			enabled := a.notifyPrefs.GetUntracked().Enabled
			return []desktop.MenuItem{
				{Label: locales.TrayShowApp(cx), OnSelect: mainWindow.Focus},
				{
					Label:     locales.SettingsNotifShow(cx),
					Checkable: true,
					Checked:   enabled && !a.notificationsBlocked(),
					Disabled:  a.notificationsBlocked(),
					OnSelect:  func() { a.switchNotifications(cx, !enabled) },
				},
				{Separator: true},
				{Label: locales.TrayQuit(cx), Role: desktop.MenuQuit},
			}
		},
	}
	// A tray host looks an icon name up in its own theme, which lacks the
	// app's icon until it is installed, so every platform gets pixels.
	switch cx.Env().OS() {
	case core.OSMacOS:
		opts.Icon, opts.Template = assets.TrayTemplateIcon, true
	case core.OSLinux:
		// Draw the monochrome symbol through a tray view so nsgo adapts its
		// color to the panel's light/dark appearance and rasterizes it cleanly
		// at each StatusNotifierItem icon size.
		opts.View = func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(22)),
					Height:         core.Pt(uiPt(22)),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Icon{
						SVG: assets.TraySymbol(),
						StyleFunc: func() core.Style {
							c := core.RGB(0x000000)
							if cx.Dark() {
								c = core.RGB(0xffffff)
							}
							return core.Style{Width: core.Pt(uiPt(18)), Height: core.Pt(uiPt(18)), Color: c}
						},
					},
				},
			}
		}
	default:
		opts.Icon = assets.TrayIcon
	}
	tray := desktop.NewTray(cx, opts)

	// On macOS, keep the app out of the Dock and app switcher while the main
	// window is hidden to the tray, and restore it whenever any entry point
	// shows the window again.
	if mainWindow != nil && cx.Env().OS() == core.OSMacOS {
		dockVisible := true
		cx.Effect(func() {
			visible := mainWindow.Visible()
			if mainWindow.Closed() || visible == dockVisible {
				return
			}
			dockVisible = visible
			desktop.SetDockVisible(cx, visible)
		})
	}

	// Without a visible icon, as on GNOME without AppIndicator support, a
	// hidden window could not be brought back, so closing still quits.
	mainWindow.OnClosing(cx, func(c *desktop.WindowClosing) {
		if tray.Visible() && !a.IsStartupDowngraded() {
			c.Cancel()
			mainWindow.Hide()
		}
	})
}
