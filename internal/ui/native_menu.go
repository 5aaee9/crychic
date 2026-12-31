// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

type dropdownMenu struct {
	testID     string
	label      func() string
	trigger    core.Node
	style      core.Style
	align      core.Align
	adwHeading bool
	disabled   func() bool
	items      []dropdownItem
}

type dropdownItem struct {
	icon      func() *core.SVG
	label     func() string
	checked   func() bool
	disabled  func() bool
	visible   func() bool
	onSelect  func()
	separator bool
}

func radioChoice(label func() string, checked func() bool, onSelect func()) dropdownItem {
	return dropdownItem{label: label, checked: checked, onSelect: onSelect}
}

func useNativeMenu(cx *core.Scope) bool {
	env := cx.Env()
	switch env.OS() {
	case core.OSMacOS, core.OSIOS, core.OSWindows, core.OSAndroid:
		return !env.Simulated()
	}
	return false
}

func (m dropdownMenu) nativeItems() []core.MenuItem {
	items := make([]core.MenuItem, 0, len(m.items))
	for _, item := range m.items {
		if item.visible != nil && !item.visible() {
			continue
		}
		if item.separator {
			items = append(items, core.MenuItem{Separator: true})
			continue
		}
		entry := core.MenuItem{Label: item.label(), OnSelect: item.onSelect, Disabled: item.disabled != nil && item.disabled()}
		if item.icon != nil {
			entry.Icon = core.MenuIcon{SVG: item.icon()}
		}
		if item.checked != nil {
			entry.Radio = true
			entry.Checked = item.checked()
		}
		items = append(items, entry)
	}
	return items
}

func (a *App) dropdown(cx *core.Scope, menu dropdownMenu) core.Node {
	if menu.style.Cursor == core.CursorAuto {
		menu.style.Cursor = core.CursorPointer
	}
	return core.Show{
		When: func() bool { return useNativeMenu(cx) },
		Then: func(*core.Scope) core.Node {
			return base.MenuButton{
				TestID: menu.testID, LabelFunc: menu.label, Style: menu.style,
				Children: []core.Node{menu.trigger}, Items: menu.nativeItems, Disabled: menu.disabled,
			}
		},
		Else: func(cx *core.Scope) core.Node {
			items := make([]core.Node, 0, len(menu.items)+1)
			if menu.adwHeading {
				items = append(items, a.adwContextMenuHeading(menu.label))
			}
			for _, item := range menu.items {
				var row core.Node
				switch {
				case item.separator:
					row = a.adwContextMenuSeparator()
				case item.checked != nil:
					row = a.adwContextMenuRadioItemFunc(item.icon, item.label, item.checked, item.onSelect)
				default:
					row = a.adwContextMenuItemDisabledFunc(item.icon, item.label, item.disabled, item.onSelect)
				}
				if item.visible != nil {
					items = append(items, core.Show{When: item.visible, Then: func(*core.Scope) core.Node { return row }})
				} else {
					items = append(items, row)
				}
			}
			popup := a.adwDropdownMenu(menu.style, menu.align, menu.label, menu.testID, menu.trigger, items...)
			if menu.disabled != nil {
				open := core.NewSignal(cx, false)
				popup.Open = func() bool { return !menu.disabled() && open.Get() }
				popup.OnOpenChange = func(v bool, _ base.Reason) { open.Set(v && !menu.disabled()) }
			}
			return popup
		},
	}
}
