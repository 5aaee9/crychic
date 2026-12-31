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
	icon        func() *core.SVG
	symbol      string
	key         string
	submenu     []dropdownItem
	destructive bool
	checkbox    bool
	label       func() string
	checked     func() bool
	disabled    func() bool
	visible     func() bool
	onSelect    func()
	separator   bool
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

func nativeDesktopMenu(cx *core.Scope) bool {
	env := cx.Env()
	return !env.Simulated() && (env.OS() == core.OSMacOS || env.OS() == core.OSWindows)
}

func nativeContextMenu(cx *core.Scope, trigger core.Node, items func() []dropdownItem, onOpenChange func(bool)) core.View {
	v := core.View{Children: []core.Node{trigger}}
	build := func() []core.MenuItem { return nativeMenuItems(items()) }
	if cx.Env().OS() == core.OSIOS {
		v.IOS.ContextMenu = build
		return v
	}
	v.OnContextMenu = func(e core.ContextMenuEvent) {
		entries := core.Untracked(cx, build)
		if len(entries) == 0 {
			e.Decline()
			return
		}
		at := e.Anchor
		if at.Size.Width == 0 && at.Size.Height == 0 {
			at = core.Bounds{Origin: e.PagePosition}
		}
		// Opening replaces the preceding popup synchronously, even on the same row.
		closed := false
		cx.PopupMenuBelow(entries, at, func() {
			closed = true
			if onOpenChange != nil && !cx.Disposed() {
				onOpenChange(false)
			}
		})
		if !closed && onOpenChange != nil {
			onOpenChange(true)
		}
	}
	return v
}

func (m dropdownMenu) nativeItems() []core.MenuItem { return nativeMenuItems(m.items) }

func nativeMenuItems(choices []dropdownItem) []core.MenuItem {
	items := make([]core.MenuItem, 0, len(choices))
	separator := false
	for _, item := range choices {
		if item.visible != nil && !item.visible() {
			continue
		}
		if item.separator {
			separator = len(items) > 0
			continue
		}
		entry := core.MenuItem{Label: item.label(), Symbol: item.symbol, OnSelect: item.onSelect, Disabled: item.disabled != nil && item.disabled()}
		if item.submenu != nil {
			entry.Items = nativeMenuItems(item.submenu)
			if len(entry.Items) == 0 {
				continue
			}
		}
		if item.icon != nil {
			entry.Icon = core.MenuIcon{SVG: item.icon()}
		}
		if item.checked != nil {
			entry.Checkable = item.checkbox
			entry.Radio = !item.checkbox
			entry.Checked = item.checked()
		}
		if separator {
			items = append(items, core.MenuItem{Separator: true})
			separator = false
		}
		items = append(items, entry)
	}
	return items
}

func (a *App) adwMenuRows(cx *core.Scope, items []dropdownItem) []core.Node {
	rows := make([]core.Node, 0, len(items))
	for _, item := range items {
		var row core.Node
		switch {
		case item.separator:
			row = a.adwContextMenuSeparator()
		case item.submenu != nil:
			row = a.adwContextMenuSubmenuFunc(cx, item.key, item.icon, item.label, a.adwMenuRows(cx, item.submenu)...)
		case item.destructive:
			row = a.adwContextMenuDestructiveItemFunc(item.icon, item.label, item.onSelect)
		case item.checked != nil:
			role := core.RoleMenuItemRadio
			if item.checkbox {
				role = core.RoleMenuItemCheckbox
			}
			row = a.adwContextMenuCheckedItemFunc(role, item.icon, item.label, item.checked, item.onSelect)
		default:
			row = a.adwContextMenuItemDisabledFunc(item.icon, item.label, item.disabled, item.onSelect)
		}
		if item.visible != nil {
			rows = append(rows, core.Show{When: item.visible, Then: func(*core.Scope) core.Node { return row }})
		} else {
			rows = append(rows, row)
		}
	}
	return rows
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
			items = append(items, a.adwMenuRows(cx, menu.items)...)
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
