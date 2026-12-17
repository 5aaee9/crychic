// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// namedAction is an action labeled by msg in the UI's language, which its
// English label finds too.
func namedAction(cx *core.Scope, id string, msg func(locales.Messages) string, icon func() *core.SVG, run func()) paletteAction {
	act := paletteAction{id: id, label: msg(locales.For(cx)), icon: icon, run: run}
	if en := msg(locales.In("en")); en != act.label {
		act.keywords = []string{en}
	}
	return act
}

// matchPaletteActions lists the actions text matches, best first, or all of
// them without text.
func matchPaletteActions(actions []paletteAction, text string) []paletteAction {
	items := make([]base.CommandItem, len(actions))
	byID := make(map[string]paletteAction, len(actions))
	for i, act := range actions {
		items[i] = base.CommandItem{ID: act.id, Label: act.label, Keywords: act.keywords}
		byID[act.id] = act
	}
	matched := base.FilterCommands(items, text)
	out := make([]paletteAction, len(matched))
	for i, it := range matched {
		out[i] = byID[it.ID]
	}
	return out
}

// paletteCommands are the app's actions the palette runs: those of the app,
// then those of the open room.
func (a *App) paletteCommands(cx *core.Scope) []paletteAction {
	var acts []paletteAction
	if !a.isGuestAccount() {
		acts = append(acts,
			namedAction(cx, "new-room", locales.Messages.CreateRoomTitle, lucide.Plus, func() { a.openCreateRoom(createRoomTarget{}) }),
			namedAction(cx, "new-space", locales.Messages.CreateSpaceTitle, lucide.LayoutGrid, func() { a.openCreateRoom(createRoomTarget{Space: true}) }),
		)
	}
	acts = append(acts,
		namedAction(cx, "join", locales.Messages.SpaceRailJoin, lucide.Compass, a.openRoomDirectory),
		namedAction(cx, "theme", locales.Messages.ThemeSwitchMenu, lucide.SunMoon, func() { a.toggleTheme(cx) }),
		namedAction(cx, "downloads", locales.Messages.SidebarDownloads, lucide.Download, func() { a.downloadsOpen.Set(true) }),
		namedAction(cx, "copy-id", locales.Messages.SidebarCopyMatrixID, lucide.Copy, func() {
			if uid := a.selfUserID(); uid != "" {
				cx.SetClipboard(string(uid))
				a.showToast(locales.SidebarCopiedMatrixID(cx))
			}
		}),
	)
	if !a.notificationsBlocked() {
		on := a.notifyPrefs.Get().Enabled
		act := namedAction(cx, "notifications", locales.Messages.SettingsNotifShow, lucide.Bell, func() { a.switchNotifications(cx, !on) })
		act.checked = &on
		acts = append(acts, act)
	}
	rid := a.selectedRoom.Get()
	var joined, left bool
	a.store.WithRLock(func(st *state.Store) {
		_, joined = st.Rooms[rid]
		_, left = st.LeftRooms[rid]
	})
	if !joined && !left {
		return acts
	}
	searchAct := namedAction(cx, "pane-"+string(headerSearch), headerSearch.labelIn, headerSearch.icon, func() {
		a.openRoomMessageSearch(rid)
	})
	searchAct.keepOpen = true
	acts = append(acts, searchAct)
	if !joined {
		return acts
	}
	pane := func(act headerAction) paletteAction {
		return namedAction(cx, "pane-"+string(act), act.labelIn, act.icon, func() { a.openRightPane(string(act)) })
	}
	if a.threadsSupported() {
		acts = append(acts, pane(headerThreads))
	}
	acts = append(acts, pane(headerMembers), pane(headerAttachments),
		namedAction(cx, "room-details", locales.Messages.RoomDetails, lucide.Info, func() { a.openDetails(cx, rid) }))
	return acts
}

// openRoomDirectory opens the palette on the public room directory.
func (a *App) openRoomDirectory() { a.openGlobalSearchIn(paletteRooms) }
