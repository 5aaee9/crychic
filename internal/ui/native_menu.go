// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

type sidebarMenu struct {
	testID     string
	icon       func() *core.SVG
	label      func(*core.Scope) string
	adwHeading bool
	items      []sidebarMenuItem
}

type sidebarMenuItem struct {
	icon      func() *core.SVG
	label     func(*core.Scope) string
	checked   func() bool
	onSelect  func()
	separator bool
}

func useNativeMenu(cx *core.Scope) bool {
	env := cx.Env()
	switch env.OS() {
	case core.OSMacOS, core.OSIOS, core.OSWindows, core.OSAndroid:
		return !env.Simulated()
	}
	return false
}

func (m sidebarMenu) nativeItems(cx *core.Scope) []core.MenuItem {
	items := make([]core.MenuItem, len(m.items))
	for i, item := range m.items {
		if item.separator {
			items[i].Separator = true
			continue
		}
		items[i] = core.MenuItem{Label: item.label(cx), OnSelect: item.onSelect}
		if item.icon != nil {
			items[i].Icon = core.MenuIcon{SVG: item.icon()}
		}
		if item.checked != nil {
			items[i].Radio = true
			items[i].Checked = item.checked()
		}
	}
	return items
}

func (a *App) sidebarDropdown(cx *core.Scope, menu sidebarMenu) core.Node {
	label := func() string { return menu.label(cx) }
	trigger := a.sidebarMenuTrigger(menu.icon, label)
	return core.Show{
		When: func() bool { return useNativeMenu(cx) },
		Then: func(cx *core.Scope) core.Node {
			return base.MenuButton{
				LabelFunc: label,
				TestID:    menu.testID,
				Style:     core.Style{Cursor: core.CursorPointer},
				Children:  []core.Node{trigger},
				Items:     func() []core.MenuItem { return menu.nativeItems(cx) },
			}
		},
		Else: func(cx *core.Scope) core.Node {
			items := make([]core.Node, 0, len(menu.items)+1)
			if menu.adwHeading {
				items = append(items, a.adwContextMenuHeading(label))
			}
			for _, item := range menu.items {
				text := func() string { return item.label(cx) }
				switch {
				case item.separator:
					items = append(items, a.adwContextMenuSeparator())
				case item.checked != nil:
					items = append(items, a.adwContextMenuRadioItemFunc(item.icon, text, item.checked, item.onSelect))
				default:
					items = append(items, a.adwContextMenuItemFunc(item.icon, text, item.onSelect))
				}
			}
			return a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, menu.testID, trigger, items...)
		},
	}
}
