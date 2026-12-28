// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	desktoplocales "github.com/nsgo-dev/nsgo/desktop/locales"
	"github.com/nsgo-dev/nsgo/updater"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

const (
	websiteURL  = "https://crychic.moe"
	newIssueURL = "https://github.com/crychic-dev/crychic/issues/new/choose"
)

// appMenuRoom is what the Room menu shows of the open room; zero when no
// room is open.
type appMenuRoom struct {
	id                             id.RoomID
	joined, left                   bool
	alias                          string
	dmUser                         id.UserID
	unread, favourite, lowPriority bool
	notify                         state.RoomNotifyLevel
}

type appMenuAccount struct {
	id, name, userID string
	active, locked   bool
}

type appMenuFlags struct {
	workspace, guest, threads bool
	notifyOn, notifyBlocked   bool
	checkUpdates, addAccount  bool
	room                      appMenuRoom
}

// appMenuState is what the application and Dock menus show. The menus are
// built again when it changes, not on every sync that bumps the store.
type appMenuState struct {
	appMenuFlags
	accounts []appMenuAccount
}

func appMenuStateEqual(x, y appMenuState) bool {
	return x.appMenuFlags == y.appMenuFlags && slices.Equal(x.accounts, y.accounts)
}

func (a *App) readAppMenuState(cx *core.Scope) appMenuState {
	var s appMenuState
	s.checkUpdates = updater.CapabilityOf(cx).Channels
	s.notifyOn = a.notifyPrefs.Get().Enabled
	s.notifyBlocked = a.notificationsBlocked()
	s.addAccount = a.accounts != nil
	for _, sum := range a.accountSummaries() {
		s.accounts = append(s.accounts, appMenuAccount{
			id: sum.ID, name: sum.DisplayName, userID: string(sum.UserID),
			active: sum.Active, locked: sum.Locked,
		})
	}
	s.workspace = a.workspaceShown() && !a.addingAccount.Get()
	if !s.workspace {
		return s
	}
	s.guest = a.isGuestAccount()
	s.threads = a.threadsSupported()
	s.room = a.readAppMenuRoom(a.selectedRoom.Get())
	return s
}

func (a *App) readAppMenuRoom(rid id.RoomID) appMenuRoom {
	if rid == "" || a.store == nil {
		return appMenuRoom{}
	}
	r := appMenuRoom{id: rid}
	a.store.WithRLock(func(st *state.Store) {
		if room := st.Rooms[rid]; room != nil {
			r.joined = true
			r.alias = string(room.CanonicalAlias)
			r.dmUser = room.DMUserID
			r.unread, r.favourite, r.lowPriority = room.IsUnread(), room.IsFavourite(), room.IsLowPriority()
		} else if lr := st.LeftRooms[rid]; lr != nil {
			r.left = true
			r.alias = string(lr.Room.CanonicalAlias)
		}
	})
	switch {
	case r.joined:
		r.notify = a.roomNotifyLevel(rid)
	case !r.left:
		return appMenuRoom{}
	}
	return r
}

// installApplicationMenu sets the menu bar and the app icon's menu on the
// desktops. During startup (including a blocked downgrade) it leaves the
// platform's default menu in place, so no item acts on an unready app.
func (a *App) installApplicationMenu(cx *core.Scope) {
	if !desktop.IsAvailable(cx) {
		return
	}
	platform := cx.Env().OS()
	if platform != core.OSMacOS {
		// The window keeps its Libadwaita look; Alt or F10 shows the bar,
		// and its shortcuts work while it hides.
		desktop.SetMenuBar(cx, desktop.MenuBarAutoHide)
	}
	menuState := core.NewMemoFunc(cx, func() appMenuState { return a.readAppMenuState(cx) }, appMenuStateEqual)
	cx.Effect(func() {
		if a.startupState.Get() != "ready" {
			desktop.SetApplicationMenu(cx, nil)
			desktop.SetDockMenu(cx, nil)
			return
		}
		s := menuState.Get()
		m := appMenu{a: a, cx: cx, mac: platform == core.OSMacOS, s: s}
		desktop.SetApplicationMenu(cx, m.bar())
		desktop.SetDockMenu(cx, m.dock(platform))
	})
}

// appMenu builds the menus from one appMenuState.
type appMenu struct {
	a   *App
	cx  *core.Scope
	mac bool
	s   appMenuState
}

// run brings the main window forward before fn, as a Dock or Jump List
// item may be chosen while the window hides in the tray.
func (m appMenu) run(fn func()) func() {
	return func() {
		if w := desktop.MainWindow(m.cx); w != nil {
			w.Focus()
		}
		fn()
	}
}

func (m appMenu) bar() []desktop.MenuItem {
	cx := m.cx
	var bar []desktop.MenuItem
	if m.mac {
		bar = append(bar, desktop.MenuItem{Label: locales.AppName(cx), Items: m.appItems()})
	}
	bar = append(bar,
		desktop.MenuItem{Label: desktoplocales.File(cx), Items: m.fileItems()},
		desktop.MenuItem{Label: desktoplocales.Edit(cx), Items: m.editItems()},
		desktop.MenuItem{Label: desktoplocales.View(cx), Items: m.viewItems()},
		desktop.MenuItem{Label: locales.AppMenuRoom(cx), Items: m.roomItems()},
		desktop.MenuItem{Label: locales.AppMenuAccount(cx), Items: m.accountItems()},
	)
	if m.mac {
		bar = append(bar, desktop.MenuItem{Label: desktoplocales.Window(cx), Role: desktop.MenuWindowMenu, Items: []desktop.MenuItem{
			{Role: desktop.MenuMinimize},
			{Role: desktop.MenuZoom},
			{Separator: true},
			{Role: desktop.MenuBringAllToFront},
		}})
	}
	return append(bar, desktop.MenuItem{Label: desktoplocales.Help(cx), Role: desktop.MenuHelpMenu, Items: m.helpItems()})
}

func (m appMenu) settingsItem() desktop.MenuItem {
	return desktop.MenuItem{Label: locales.AppMenuSettings(m.cx), Shortcut: "mod+,", OnSelect: m.run(func() {
		if !m.a.settingsOpen.GetUntracked() {
			m.a.openSettings()
		}
	})}
}

func (m appMenu) checkUpdatesItem() desktop.MenuItem {
	return desktop.MenuItem{Label: desktoplocales.CheckForUpdates(m.cx), OnSelect: func() { updater.Check(m.cx) }}
}

func (m appMenu) appItems() []desktop.MenuItem {
	items := []desktop.MenuItem{{Role: desktop.MenuAbout}, {Separator: true}, m.settingsItem()}
	if m.s.checkUpdates {
		items = append(items, m.checkUpdatesItem())
	}
	return append(items,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuServices},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuHide},
		desktop.MenuItem{Role: desktop.MenuHideOthers},
		desktop.MenuItem{Role: desktop.MenuShowAll},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Role: desktop.MenuQuit},
	)
}

func (m appMenu) newRoomItem() desktop.MenuItem {
	return desktop.MenuItem{
		Label: locales.AppMenuNewRoom(m.cx), Shortcut: "mod+n", Disabled: !m.s.workspace || m.s.guest,
		OnSelect: m.run(func() { m.a.openCreateRoom(createRoomTarget{}) }),
	}
}

func (m appMenu) startDirectChatItem() desktop.MenuItem {
	return desktop.MenuItem{
		Label: locales.AppMenuStartDirectChat(m.cx), Disabled: !m.s.workspace || m.s.guest,
		OnSelect: m.run(m.a.openStartDirectChat),
	}
}

func (m appMenu) joinItem() desktop.MenuItem {
	return desktop.MenuItem{Label: locales.AppMenuJoin(m.cx), Disabled: !m.s.workspace, OnSelect: m.run(m.a.openRoomDirectory)}
}

func (m appMenu) notificationsItem() desktop.MenuItem {
	on := m.s.notifyOn
	return desktop.MenuItem{
		Label: locales.SettingsNotifShow(m.cx), Checkable: true,
		Checked: on && !m.s.notifyBlocked, Disabled: m.s.notifyBlocked,
		OnSelect: func() { m.a.switchNotifications(m.cx, !on) },
	}
}

func (m appMenu) fileItems() []desktop.MenuItem {
	items := []desktop.MenuItem{
		m.newRoomItem(),
		{
			Label: locales.AppMenuNewSpace(m.cx), Disabled: !m.s.workspace || m.s.guest,
			OnSelect: m.run(func() { m.a.openCreateRoom(createRoomTarget{Space: true}) }),
		},
		m.startDirectChatItem(),
		m.joinItem(),
		{Separator: true},
	}
	if !m.mac {
		items = append(items, m.settingsItem(), desktop.MenuItem{Separator: true})
	}
	items = append(items, desktop.MenuItem{Role: desktop.MenuClose})
	if !m.mac {
		items = append(items, desktop.MenuItem{Role: desktop.MenuQuit})
	}
	return items
}

func (m appMenu) editItems() []desktop.MenuItem {
	r := m.s.room
	return []desktop.MenuItem{
		{Role: desktop.MenuUndo},
		{Role: desktop.MenuRedo},
		{Separator: true},
		{Role: desktop.MenuCut},
		{Role: desktop.MenuCopy},
		{Role: desktop.MenuPaste},
		{Role: desktop.MenuPasteAndMatchStyle},
		{Role: desktop.MenuDelete},
		{Role: desktop.MenuSelectAll},
		{Separator: true},
		{
			Label: locales.AppMenuFind(m.cx), Shortcut: "mod+f", Disabled: r.id == "",
			OnSelect: m.run(func() { m.a.openRoomMessageSearch(r.id) }),
		},
		{Separator: true},
		{Label: desktoplocales.Speech(m.cx), Items: []desktop.MenuItem{
			{Role: desktop.MenuStartSpeaking},
			{Role: desktop.MenuStopSpeaking},
		}},
	}
}

func (m appMenu) viewItems() []desktop.MenuItem {
	cx := m.cx
	return []desktop.MenuItem{
		{
			Label: locales.AppMenuSearch(cx), Shortcut: "mod+k", Disabled: !m.s.workspace,
			OnSelect: m.run(func() { m.a.openGlobalSearchIn(paletteAll) }),
		},
		{Separator: true},
		{Label: locales.ThemeSwitchMenu(cx), OnSelect: func() { m.a.toggleTheme(cx) }},
		{Label: locales.SidebarTransfers(cx), Disabled: !m.s.workspace, OnSelect: m.run(func() { m.a.downloadsOpen.Set(true) })},
		m.notificationsItem(),
		{Separator: true},
		{Role: desktop.MenuToggleFullScreen},
	}
}

func (m appMenu) roomItems() []desktop.MenuItem {
	cx, a, r := m.cx, m.a, m.s.room
	rid, off := r.id, !r.joined
	toggle := func(on bool, t roomToggle) desktop.MenuItem {
		label := t.onLabel(cx)
		if on {
			label = t.offLabel(cx)
		}
		return desktop.MenuItem{Label: label, Disabled: off, OnSelect: func() { a.toggleRoom(rid, t) }}
	}
	pane := func(act headerAction) desktop.MenuItem {
		return desktop.MenuItem{Label: act.label(cx), Disabled: off, OnSelect: m.run(func() { a.openRightPane(string(act)) })}
	}
	notify := make([]desktop.MenuItem, 0, len(roomNotifyChoices))
	for _, c := range roomNotifyChoices {
		notify = append(notify, desktop.MenuItem{
			Label: c.menu(cx), Radio: true, Checked: r.joined && r.notify == c.level, Disabled: off,
			OnSelect: func() { a.setRoomNotifyLevel(cx, rid, c) },
		})
	}
	items := []desktop.MenuItem{
		toggle(r.unread, roomUnreadToggle),
		toggle(r.favourite, roomFavouriteToggle),
		toggle(r.lowPriority, roomLowPriorityToggle),
		{Label: locales.RoomNotifyMenu(cx), Disabled: off, Items: notify},
		{Separator: true},
	}
	if m.s.threads {
		items = append(items, pane(headerThreads))
	}
	items = append(items,
		pane(headerMembers),
		pane(headerAttachments),
		desktop.MenuItem{Label: locales.AppMenuPinned(cx), Disabled: off, OnSelect: m.run(func() { a.pinnedOpen.Set(true) })},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Label: locales.RoomDetails(cx), Disabled: off, OnSelect: m.run(func() { a.openDetails(cx, rid) })},
	)
	if r.dmUser != "" {
		items = append(items, desktop.MenuItem{Label: locales.UserDetails(cx), OnSelect: m.run(func() { a.openUserDetails(cx, r.dmUser, rid) })})
	}
	items = append(items, desktop.MenuItem{Separator: true})
	if r.alias != "" {
		items = append(items, desktop.MenuItem{Label: locales.RoomCopyAddress(cx), OnSelect: func() {
			cx.SetClipboard(r.alias)
			a.showToast(locales.RoomCopiedAddress(cx))
		}})
	}
	items = append(items,
		desktop.MenuItem{Label: locales.RoomCopyID(cx), Disabled: rid == "", OnSelect: func() {
			cx.SetClipboard(string(rid))
			a.showToast(locales.RoomCopiedID(cx))
		}},
		desktop.MenuItem{Label: locales.ReportRoom(cx), Disabled: off, OnSelect: m.run(func() { a.openReportRoom(rid, false) })},
		desktop.MenuItem{Separator: true},
	)
	if r.left {
		return append(items, desktop.MenuItem{Label: locales.RoomForget(cx), OnSelect: m.run(func() { a.forgetRoomTarget.Set(rid) })})
	}
	return append(items, desktop.MenuItem{Label: locales.RoomLeave(cx), Disabled: off, OnSelect: m.run(func() { a.leaveRoomTarget.Set(rid) })})
}

func (m appMenu) accountItems() []desktop.MenuItem {
	cx, a := m.cx, m.a
	var items []desktop.MenuItem
	for i, acc := range m.s.accounts {
		item := desktop.MenuItem{
			Label: acc.name, Subtitle: acc.userID, Radio: true, Checked: acc.active, Disabled: acc.locked,
			OnSelect: m.run(func() { a.switchAccount(acc.id) }),
		}
		switch {
		case acc.name == "" && acc.userID != "":
			item.Label, item.Subtitle = acc.userID, ""
		case acc.name == "":
			item.Label = locales.CommonUser(cx)
		}
		if i < 9 {
			item.Shortcut = "mod+" + strconv.Itoa(i+1)
		}
		items = append(items, item)
	}
	if len(items) > 0 {
		items = append(items, desktop.MenuItem{Separator: true})
	}
	if m.s.addAccount {
		items = append(items, desktop.MenuItem{Label: locales.AppMenuAddAccount(cx), OnSelect: m.run(func() { a.startAddAccount(cx) })})
	}
	return append(items, desktop.MenuItem{Label: locales.SidebarCopyMatrixID(cx), Disabled: !m.s.workspace, OnSelect: func() {
		if uid := a.selfUserID(); uid != "" {
			cx.SetClipboard(string(uid))
			a.showToast(locales.SidebarCopiedMatrixID(cx))
		}
	}})
}

func (m appMenu) helpItems() []desktop.MenuItem {
	cx := m.cx
	items := []desktop.MenuItem{
		{Label: locales.AppMenuWebsite(cx), OnSelect: func() { cx.OpenURL(websiteURL, nil) }},
		{Label: locales.AppMenuReleaseNotes(cx), OnSelect: func() { cx.OpenURL(releasesURL, nil) }},
		{Label: locales.AppMenuReportIssue(cx), OnSelect: func() { cx.OpenURL(newIssueURL, nil) }},
		{Separator: true},
		{Label: locales.SettingsAboutOpenLogs(cx), OnSelect: func() { m.a.openLogsFolder(cx) }},
	}
	if m.mac {
		return items
	}
	items = append(items, desktop.MenuItem{Separator: true})
	if m.s.checkUpdates {
		items = append(items, m.checkUpdatesItem())
	}
	return append(items, desktop.MenuItem{
		Label:    desktoplocales.AboutApp(cx, locales.AppName(cx)),
		OnSelect: m.run(func() { m.a.openSettingsTab("about") }),
	})
}

// dock is the app icon's menu: the Dock's on macOS, a launcher quicklist
// on Linux and the Jump List's tasks on Windows.
func (m appMenu) dock(platform core.OS) []desktop.MenuItem {
	items := []desktop.MenuItem{m.newRoomItem(), m.startDirectChatItem(), m.joinItem(), {Separator: true}}
	// A Jump List drops check marks, which would leave the switch's state unsaid.
	if platform != core.OSWindows {
		items = append(items, m.notificationsItem(), desktop.MenuItem{Separator: true})
	}
	return append(items, m.settingsItem())
}
