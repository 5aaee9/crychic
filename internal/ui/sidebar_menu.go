// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) sidebarRoomMenu(cx *core.Scope, trigger core.Node, row func() sidebarRow, openMenu *core.Signal[sidebarRowKey]) core.Node {
	if !nativeDesktopMenu(cx) {
		return a.adwContextMenu(core.Style{}, nil, trigger, core.Dynamic(func(menuCx *core.Scope) core.Node {
			return core.Group(a.adwMenuRows(menuCx, a.sidebarRoomItems(menuCx, row().room)))
		}))
	}

	var opened sidebarRowKey
	return nativeContextMenu(cx, trigger, func() []dropdownItem {
		current := row()
		key, space, account := current.key(), a.selectedSpace.Get(), a.activeAccountKey()
		items := a.sidebarRoomItems(cx, current.room)
		// A desktop may deliver the choice after closing the popup. Validate
		// the original occurrence, not the highlight or just the room ID.
		guardSidebarMenu(items, func() bool {
			return !cx.Disposed() && row().key() == key && a.selectedSpace.Get() == space && a.activeAccountKey() == account
		})
		return items
	}, func(open bool) {
		if open {
			opened = row().key()
			openMenu.Set(opened)
		} else if openMenu.GetUntracked() == opened {
			openMenu.Set(sidebarRowKey{})
		}
	})
}

func guardSidebarMenu(items []dropdownItem, current func() bool) {
	for i := range items {
		if selectItem := items[i].onSelect; selectItem != nil {
			items[i].onSelect = func() {
				if current() {
					selectItem()
				}
			}
		}
		guardSidebarMenu(items[i].submenu, current)
	}
}

func (a *App) sidebarRoomItems(cx *core.Scope, room *state.Room) []dropdownItem {
	if room == nil || room.ID == "" {
		return nil
	}
	rid := room.ID
	details := func() { a.openDetails(cx, rid) }
	organize := []dropdownItem{
		a.roomToggleMenuItem(cx, room, roomLowPriorityToggle),
		{icon: lucide.Tag, label: func() string { return locales.RoomTagsMenu(cx) }, onSelect: details},
		a.addToSpaceMenuItem(cx, room),
	}
	organize = append(organize, a.spaceChildActions(cx, rid, room.Name)...)
	return []dropdownItem{
		a.roomToggleMenuItem(cx, room, roomUnreadToggle),
		a.roomToggleMenuItem(cx, room, roomFavouriteToggle),
		{key: "room-organize", icon: lucide.SlidersHorizontal, label: func() string { return locales.RoomOrganizeMenu(cx) }, submenu: organize},
		a.roomNotifySubmenu(cx, rid),
		{separator: true},
		{icon: lucide.Info, symbol: "info.circle", label: func() string { return locales.RoomDetails(cx) }, onSelect: details},
		{
			icon: lucide.User, label: func() string { return locales.UserDetails(cx) },
			visible:  func() bool { return room.DMUserID != "" },
			onSelect: func() { a.openUserDetails(cx, room.DMUserID, rid) },
		},
		{
			key: "room-more", icon: lucide.Ellipsis, label: func() string { return locales.RoomMoreMenu(cx) },
			submenu: []dropdownItem{
				{
					icon: lucide.Copy, symbol: "doc.on.doc", label: func() string { return locales.RoomCopyID(cx) },
					onSelect: func() {
						cx.SetClipboard(string(rid))
						a.showToast(locales.RoomCopiedID(cx))
					},
				},
				{icon: lucide.Flag, symbol: "flag", label: func() string { return locales.ReportRoom(cx) }, onSelect: func() { a.openReportRoom(rid, false) }},
			},
		},
		{separator: true},
		{icon: lucide.LogOut, label: func() string { return locales.RoomLeave(cx) }, destructive: true, onSelect: func() { a.openLeaveRoom(rid) }},
	}
}
