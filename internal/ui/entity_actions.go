// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type menuAction struct {
	ID          string
	Icon        func() *core.SVG
	Label       func(*core.Scope) string
	When        func() bool
	OnSelect    func(*core.Scope)
	Destructive bool
}

type menuSection struct {
	ID      string
	Entries []messageMenuEntry
}

func actionSection(id string, actions ...menuAction) menuSection {
	section := menuSection{ID: id, Entries: make([]messageMenuEntry, 0, len(actions))}
	for _, action := range actions {
		section.Entries = append(section.Entries, menuItemEntry(action))
	}
	return section
}

type userActions struct {
	properties, directChat, mention, copyID, report, ignore menuAction
}

func (a *App) userActions(uid id.UserID, self bool, chat func() directChatAction, afterMention func()) userActions {
	other := func() bool { return uid != "" && !self }
	ignored := func() bool { return a.isUserIgnored(uid) }
	return userActions{
		properties: menuAction{
			ID: "properties", Icon: lucide.Info, Label: locales.UserProperties, When: a.canShowProperties,
			OnSelect: func(*core.Scope) { a.openUserProperties(uid) },
		},
		directChat: menuAction{
			ID: "direct-chat", Icon: lucide.MessageCircle, Label: locales.UserDirectChat,
			When: func() bool { return other() && (!a.isGuestAccount() || chat().existing != "") },
			OnSelect: func(*core.Scope) {
				a.startDirectChat(uid, chat())
			},
		},
		mention: menuAction{
			ID: "mention", Icon: lucide.AtSign, Label: locales.UserMention,
			When: func() bool {
				if uid == "" || a.selectedRoom == nil {
					return false
				}
				rid := a.selectedRoom.Get()
				return a.joinedRoomOr(rid, "") != "" && a.canComposeIn(rid)
			},
			OnSelect: func(*core.Scope) {
				a.mentionUser(uid)
				if afterMention != nil {
					afterMention()
				}
			},
		},
		copyID: menuAction{
			ID: "copy-id", Icon: lucide.Copy, Label: locales.UserCopyID,
			OnSelect: func(cx *core.Scope) {
				cx.SetClipboard(string(uid))
				a.showToast(locales.UserCopiedID(cx))
			},
		},
		report: menuAction{
			ID: "report", Icon: lucide.Flag, Label: locales.ReportUser, When: other,
			OnSelect: func(*core.Scope) { a.openReportUser(uid) },
		},
		ignore: menuAction{
			ID: "ignore", When: other,
			Icon: func() *core.SVG {
				if ignored() {
					return lucide.Eye()
				}
				return lucide.EyeOff()
			},
			Label: func(cx *core.Scope) string {
				if ignored() {
					return locales.UserUnignore(cx)
				}
				return locales.UserIgnore(cx)
			},
			OnSelect: func(cx *core.Scope) {
				if ignored() {
					a.unignoreUser(cx, uid)
				} else {
					a.openIgnoreUserConfirm(uid)
				}
			},
		},
	}
}

func (a *App) userMenuSections(cx *core.Scope, uid id.UserID, rid id.RoomID, self bool) []menuSection {
	actions := a.userActions(uid, self, func() directChatAction {
		chat := directChatAction{onStart: func() { a.showToast(locales.DetailsStartingDM(cx)) }}
		if a.matrix != nil {
			chat.existing = a.matrix.GetUserDetails(context.Background(), uid, "").ExistingDM
		}
		return chat
	}, nil)
	return []menuSection{
		actionSection("user", menuAction{
			ID: "details", Icon: lucide.User, Label: locales.UserDetails,
			OnSelect: func(*core.Scope) { a.openUserDetails(cx, uid, rid) },
		}, actions.properties, actions.directChat, actions.mention),
		actionSection("account", actions.copyID, actions.report, actions.ignore),
	}
}

type userModeration struct {
	caps                       matrix.RoomModerationCaps
	level                      int
	canEditPL, canKick, canBan bool
	muted                      bool
}

func moderationFor(caps matrix.RoomModerationCaps, membership event.Membership, level int, creator bool) userModeration {
	if creator || membership == event.MembershipBan {
		return userModeration{}
	}
	joined := membership == event.MembershipJoin
	return userModeration{
		caps:      caps,
		level:     level,
		canEditPL: joined && caps.CanChangeUserLevel(level),
		canKick:   joined && caps.CanKickUser(level),
		canBan:    caps.CanBanUser(level),
	}
}

func (a *App) userModeration(rid id.RoomID, uid id.UserID, self bool) userModeration {
	if uid == "" || self || rid == "" || a.isGuestAccount() || a.joinedRoomOr(rid, "") == "" {
		return userModeration{}
	}
	caps := a.roomModerationCaps(rid)
	if !caps.CanChangePowerLevels && !caps.CanKick && !caps.CanBan {
		return userModeration{}
	}
	mod := moderationFor(caps, a.memberRoomMembership(rid, uid), a.memberPowerLevel(rid, uid), a.memberIsCreator(rid, uid))
	mod.muted = mod.canEditPL && a.memberIsMuted(rid, uid)
	return mod
}

type moderationActions struct {
	mute, permissions, kick, ban menuAction
}

func (a *App) moderationActions(rid id.RoomID, uid id.UserID, mod userModeration, name func() string, muteDone func()) moderationActions {
	muteIcon, muteLabel := lucide.MessageSquareOff, locales.UserMuteInRoom
	if mod.muted {
		muteIcon, muteLabel = lucide.MessageSquare, locales.UserUnmuteInRoom
	}
	edit := func() bool { return mod.canEditPL }
	return moderationActions{
		mute: menuAction{
			ID: "mute", Icon: muteIcon, Label: muteLabel, When: edit,
			OnSelect: func(cx *core.Scope) { a.muteOrUnmuteMember(cx, rid, uid, name(), !mod.muted, muteDone) },
		},
		permissions: menuAction{
			ID: "permissions", Icon: lucide.ShieldCog, Label: locales.UserChangePowerLevel, When: edit,
			OnSelect: func(*core.Scope) {
				level := a.memberPowerLevel(rid, uid)
				a.openPowerLevelDialog(rid, uid, name(), level, level, false)
			},
		},
		kick: menuAction{
			ID: "kick", Icon: lucide.UserMinus, Label: locales.UserKickFromRoom, Destructive: true,
			When:     func() bool { return mod.canKick },
			OnSelect: func(*core.Scope) { a.openModerationConfirm(rid, uid, name(), "kick") },
		},
		ban: menuAction{
			ID: "ban", Icon: lucide.Ban, Label: locales.UserBanFromRoom, Destructive: true,
			When:     func() bool { return mod.canBan },
			OnSelect: func(*core.Scope) { a.openModerationConfirm(rid, uid, name(), "ban") },
		},
	}
}

func (actions moderationActions) sections() []menuSection {
	return []menuSection{
		actionSection("permissions", actions.mute, actions.permissions),
		actionSection("removal", actions.kick, actions.ban),
	}
}

func (a *App) roomDetailsAction(rid id.RoomID, space bool) menuAction {
	label := locales.RoomDetails
	if space {
		label = locales.SpaceDetails
	}
	return menuAction{
		ID: "details", Icon: lucide.Info, Label: label,
		OnSelect: func(cx *core.Scope) { a.openDetails(cx, rid) },
	}
}

func (a *App) roomToggleAction(roomID func() id.RoomID, toggle roomToggle, active bool) menuAction {
	icon, label := toggle.onIcon, toggle.onLabel
	if active {
		icon, label = toggle.offIcon, toggle.offLabel
	}
	return menuAction{
		ID: "toggle", Icon: icon, Label: label,
		OnSelect: func(*core.Scope) { a.toggleRoom(roomID(), toggle) },
	}
}

func (a *App) roomMenuSections(room resolvedRoomPill, eventID id.EventID, open func(bool)) []menuSection {
	openLabel, copyLabel, copied := locales.RoomOpen, locales.RoomCopyID, locales.RoomCopiedID
	if room.isSpace {
		openLabel, copyLabel, copied = locales.SpaceOpen, locales.SpaceCopyID, locales.SpaceCopiedID
	}
	openRoom := menuAction{
		ID: "open", Icon: lucide.ArrowUpRight, Label: openLabel,
		OnSelect: func(*core.Scope) { open(false) },
	}
	copyAddress := menuAction{
		ID: "copy-address", Icon: lucide.Copy, Label: locales.RoomCopyAddress,
		When: func() bool { return room.alias != "" },
		OnSelect: func(cx *core.Scope) {
			cx.SetClipboard(string(room.alias))
			a.showToast(locales.RoomCopiedAddress(cx))
		},
	}
	copyID := menuAction{
		ID: "copy-id", Icon: lucide.Copy, Label: copyLabel,
		When: func() bool { return room.roomID != "" },
		OnSelect: func(cx *core.Scope) {
			cx.SetClipboard(string(room.roomID))
			a.showToast(copied(cx))
		},
	}
	if !room.known {
		return []menuSection{actionSection("room", openRoom), actionSection("share", copyAddress, copyID)}
	}
	joinedRoom := !room.left && !room.isSpace
	favourite := a.roomToggleAction(func() id.RoomID { return room.roomID }, roomFavouriteToggle, room.favourite)
	favourite.ID = "favourite"
	favourite.When = func() bool { return joinedRoom && !a.isGuestAccount() }
	return []menuSection{
		actionSection("room", menuAction{
			ID: "jump", Icon: lucide.ArrowUpRight, Label: locales.MsgJumpToMessage,
			When:     func() bool { return eventID != "" && !room.isSpace },
			OnSelect: func(*core.Scope) { open(true) },
		}, openRoom, a.roomDetailsAction(room.roomID, room.isSpace), favourite),
		actionSection("share", copyAddress, menuAction{
			ID: "copy-link", Icon: lucide.Link, Label: locales.MsgCopyLink,
			OnSelect: func(cx *core.Scope) {
				cx.SetClipboard(a.matrix.RoomLink(room.roomID))
				a.showToast(locales.MsgCopiedLink(cx))
			},
		}, copyID, menuAction{
			ID: "report", Icon: lucide.Flag,
			Label:    func(cx *core.Scope) string { return reportRoomLabel(cx, room.isSpace) },
			OnSelect: func(*core.Scope) { a.openReportRoom(room.roomID, room.isSpace) },
		}),
		actionSection("danger", menuAction{
			ID: "leave", Icon: lucide.LogOut, Label: locales.RoomLeave, Destructive: true,
			When:     func() bool { return joinedRoom },
			OnSelect: func(*core.Scope) { a.leaveRoomTarget.Set(room.roomID) },
		}),
	}
}
