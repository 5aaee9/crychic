// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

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

// withKeywords lets act also match msgs, in the user's language and English.
func withKeywords(cx *core.Scope, act paletteAction, msgs ...func(locales.Messages) string) paletteAction {
	for _, msg := range msgs {
		for _, kw := range []string{msg(locales.For(cx)), msg(locales.In("en"))} {
			if kw != act.label && !slices.Contains(act.keywords, kw) {
				act.keywords = append(act.keywords, kw)
			}
		}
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

// paletteCommandsFor returns commands scoped to the nearest target in blocks,
// or app-wide + current-room commands when blocks is empty.
func (a *App) paletteCommandsFor(cx *core.Scope, blocks []paletteBlock, clearCommandPrefix func()) []paletteAction {
	if len(blocks) == 0 {
		return a.paletteCommands(cx)
	}
	nearest := blocks[len(blocks)-1]
	switch nearest.kind {
	case paletteBlockUser:
		var ctxRoom id.RoomID
		if rb, ok := blocksRoom(blocks); ok {
			ctxRoom = rb.roomID
		}
		return a.paletteUserCommands(cx, nearest, ctxRoom, clearCommandPrefix)
	case paletteBlockRoom:
		return a.paletteRoomCommands(cx, nearest.roomID, clearCommandPrefix)
	case paletteBlockSpace:
		return a.paletteSpaceCommands(cx, nearest.roomID)
	}
	return a.paletteCommands(cx)
}

func (a *App) paletteUserCommands(cx *core.Scope, target paletteBlock, ctxRoom id.RoomID, clearCommandPrefix func()) []paletteAction {
	uid := target.userID
	self := a.selfUserID()
	acts := []paletteAction{
		namedAction(cx, "user-profile", locales.Messages.UserDetails, lucide.User, func() {
			a.openUserDetails(cx, uid, ctxRoom)
		}),
	}
	if clearCommandPrefix != nil {
		searchAct := namedAction(cx, "user-search-msgs", locales.Messages.GlobalSearchScopeMessages, lucide.Search, clearCommandPrefix)
		searchAct.keepOpen = true
		acts = append(acts, searchAct)
	}
	if uid != self && !a.isGuestAccount() {
		acts = append(acts, namedAction(cx, "user-dm", locales.Messages.DetailsDirectMessage, lucide.MessageSquare, func() {
			var existing id.RoomID
			a.store.WithRLock(func(st *state.Store) {
				for rid, r := range st.Rooms {
					if r != nil && r.IsDirect() && r.DMUserID == uid && !st.HiddenByUpgradeLocked(r) {
						existing = rid
						break
					}
				}
			})
			if existing != "" {
				a.navigateRoom(existing)
				return
			}
			svc := a.matrix
			if svc == nil {
				return
			}
			go func() {
				rid, err := svc.OpenOrCreateDM(context.Background(), uid)
				a.postToRoot(func(rootCx *core.Scope) {
					if err != nil {
						a.showErrorToast(err, formatMatrixError(locales.For(rootCx), err))
						return
					}
					if rid != "" {
						a.navigateRoom(rid)
					}
				})
			}()
		}))
	}
	acts = append(acts, namedAction(cx, "user-copy-id", locales.Messages.UserCopyID, lucide.Copy, func() {
		cx.SetClipboard(string(uid))
		a.showToast(locales.UserCopiedID(cx))
	}))
	if ctxRoom != "" && uid != self && !a.isReadOnlyRoom(ctxRoom) {
		acts = append(acts,
			namedAction(cx, "user-kick", locales.Messages.UserKickFromRoom, lucide.UserMinus, func() {
				a.openModerationConfirm(ctxRoom, uid, target.label, "kick")
			}),
			namedAction(cx, "user-ban", locales.Messages.UserBanFromRoom, lucide.Ban, func() {
				a.openModerationConfirm(ctxRoom, uid, target.label, "ban")
			}),
		)
	}
	return acts
}

func (a *App) paletteRoomCommands(cx *core.Scope, rid id.RoomID, clearCommandPrefix func()) []paletteAction {
	var room state.Room
	var joined, left bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[rid]; r != nil {
			room, joined = *r, true
		} else if lr := st.LeftRooms[rid]; lr != nil {
			room, left = lr.Room, true
		}
	})
	var acts []paletteAction
	if clearCommandPrefix != nil {
		searchAct := namedAction(cx, "room-search-msgs", headerSearch.labelIn, headerSearch.icon, clearCommandPrefix)
		searchAct.keepOpen = true
		acts = append(acts, searchAct)
	}
	if joined {
		pane := func(act headerAction) paletteAction {
			return namedAction(cx, "room-pane-"+string(act), act.labelIn, act.icon, func() {
				a.navigateRoom(rid)
				a.openRightPane(string(act))
			})
		}
		if a.threadsSupported() {
			acts = append(acts, pane(headerThreads))
		}
		acts = append(acts,
			pane(headerMembers),
			pane(headerAttachments),
			namedAction(cx, "room-pinned", locales.Messages.ChatAllPinned, lucide.Pin, func() {
				a.navigateRoom(rid)
				a.pinnedOpen.Set(true)
			}),
			namedAction(cx, "room-details", locales.Messages.RoomDetails, lucide.Info, func() {
				a.openDetails(cx, rid)
			}),
		)
	}
	if room.CanonicalAlias != "" {
		alias := string(room.CanonicalAlias)
		acts = append(acts, namedAction(cx, "room-copy-alias", locales.Messages.RoomCopyAddress, lucide.Link, func() {
			cx.SetClipboard(alias)
			a.showToast(locales.RoomCopiedAddress(cx))
		}))
	}
	acts = append(acts, namedAction(cx, "room-copy-id", locales.Messages.RoomCopyID, lucide.Copy, func() {
		cx.SetClipboard(string(rid))
		a.showToast(locales.RoomCopiedID(cx))
	}))
	if joined {
		acts = append(acts, namedAction(cx, "room-leave", locales.Messages.RoomLeave, lucide.LogOut, func() {
			a.leaveRoomTarget.Set(rid)
		}))
	} else if left {
		acts = append(acts, namedAction(cx, "room-forget", locales.Messages.RoomForget, lucide.Trash, func() {
			a.forgetRoomTarget.Set(rid)
		}))
	}
	return acts
}

func (a *App) paletteSpaceCommands(cx *core.Scope, sid id.RoomID) []paletteAction {
	var sp state.Room
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[sid]; r != nil {
			sp = *r
		}
	})
	var acts []paletteAction
	acts = append(acts, namedAction(cx, "space-details", locales.Messages.SpaceDetails, lucide.Info, func() {
		a.openDetails(cx, sid)
	}))
	if !a.isGuestAccount() {
		acts = append(acts, namedAction(cx, "space-new-room", locales.Messages.CreateRoomTitle, lucide.Plus, func() {
			a.openCreateRoom(createRoomTarget{Parent: sid})
		}))
	}
	acts = append(acts, namedAction(cx, "space-mark-read", locales.Messages.RoomMarkRead, lucide.CheckCheck, func() {
		a.markSpaceRead(sid)
	}))
	if sp.CanonicalAlias != "" {
		alias := string(sp.CanonicalAlias)
		acts = append(acts, namedAction(cx, "space-copy-alias", locales.Messages.RoomCopyAddress, lucide.Link, func() {
			cx.SetClipboard(alias)
			a.showToast(locales.RoomCopiedAddress(cx))
		}))
	}
	acts = append(acts,
		namedAction(cx, "space-copy-id", locales.Messages.RoomCopyID, lucide.Copy, func() {
			cx.SetClipboard(string(sid))
			a.showToast(locales.RoomCopiedID(cx))
		}),
		namedAction(cx, "space-leave", locales.Messages.DetailsLeaveSpace, lucide.LogOut, func() {
			a.leaveRoomTarget.Set(sid)
		}),
	)
	return acts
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
		dm := namedAction(cx, "new-dm", locales.Messages.DetailsStartDirectChat, lucide.MessageCirclePlus, a.openStartDirectChat)
		dm.keepOpen = true
		acts = append(acts, dm)
	}
	acts = append(acts,
		namedAction(cx, "join", locales.Messages.SpaceRailJoin, lucide.Compass, a.openRoomDirectory),
		namedAction(cx, "theme", locales.Messages.ThemeSwitchMenu, lucide.SunMoon, func() { a.toggleTheme(cx) }),
		withKeywords(cx, namedAction(cx, "transfers", locales.Messages.SidebarTransfers, lucide.ArrowDownUp, func() { a.downloadsOpen.Set(true) }),
			locales.Messages.AttachDownload, locales.Messages.UploadPickerButton),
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

// openRoomDirectory opens the palette directly in public room directory mode.
func (a *App) openRoomDirectory() { a.openGlobalSearchIn(palettePublicRooms) }

// openStartDirectChat opens the palette in People mode, where picking a
// person leads to a direct chat with them.
func (a *App) openStartDirectChat() { a.openGlobalSearchIn(palettePeople) }
