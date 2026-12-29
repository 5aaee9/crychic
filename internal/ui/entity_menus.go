// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/matrix/mxlink"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// roomToggle is one boolean room state shown as a context menu item that
// flips it, such as favourite or marked unread.
type roomToggle struct {
	get    func(*state.Room) bool
	remote func(s *matrix.Service, ctx context.Context, roomID id.RoomID, on bool) error

	onIcon, offIcon   func() *core.SVG
	onLabel, offLabel func(*core.Scope) string
	onToast, offToast func(*core.Scope) string
	failed            func(cx *core.Scope, reason string) string
}

var roomFavouriteToggle = roomToggle{
	get:    func(r *state.Room) bool { return r.IsFavourite() },
	remote: (*matrix.Service).SetRoomFavourite,
	onIcon: lucide.Heart, offIcon: lucide.HeartOff,
	onLabel: locales.RoomFavSet, offLabel: locales.RoomFavUnset,
	onToast: locales.RoomFavAdded, offToast: locales.RoomFavRemoved,
	failed: locales.RoomFavUpdateFailed,
}

var roomLowPriorityToggle = roomToggle{
	get:    func(r *state.Room) bool { return r.IsLowPriority() },
	remote: (*matrix.Service).SetRoomLowPriority,
	onIcon: lucide.ArrowDown, offIcon: lucide.ArrowUp,
	onLabel: locales.RoomLowPrioSet, offLabel: locales.RoomLowPrioUnset,
	onToast: locales.RoomLowPrioMoved, offToast: locales.RoomLowPrioRemoved,
	failed: locales.RoomLowPrioUpdateFailed,
}

var roomUnreadToggle = roomToggle{
	get:    (*state.Room).IsUnread,
	remote: (*matrix.Service).SetRoomMarkedUnread,
	onIcon: lucide.Mail, offIcon: lucide.MailOpen,
	onLabel: locales.RoomMarkUnread, offLabel: locales.RoomMarkRead,
	onToast: locales.RoomMarkedUnread, offToast: locales.RoomMarkedRead,
	failed: locales.RoomReadUpdateFailed,
}

// roomFlag tracks a room field for reactive callers.
func (a *App) roomFlag(roomID id.RoomID, get func(*state.Room) bool) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	a.observeRoomList()
	var v bool
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			v = get(r)
		}
	})
	return v
}

func (a *App) roomOpKey(roomID id.RoomID) accountRoomKey {
	return accountRoomKey{accountID: a.activeAccountKey(), roomID: roomID}
}

func (a *App) beginRoomOp(key accountRoomKey) {
	a.pendingOps.Update(key, func(n int) int { return n + 1 })
}

func (a *App) releaseRoomOp(key accountRoomKey) {
	a.pendingOps.Update(key, func(n int) int { return n - 1 })
}

func (a *App) roomOpGuard(key accountRoomKey, svc *matrix.Service) func() bool {
	sameMatrix := a.sameMatrix(svc)
	return func() bool { return sameMatrix() && a.activeAccountKey() == key.accountID }
}

// finishRoomOp posts done to the root scope after clearing key from the
// pending count. It skips done when its account is no longer active.
func (a *App) finishRoomOp(key accountRoomKey, done func(*core.Scope)) {
	a.postToRoot(func(rootCx *core.Scope) {
		a.releaseRoomOp(key)
		if done != nil && a.activeAccountKey() == key.accountID {
			done(rootCx)
		}
	})
}

func (a *App) toggleRoom(roomID id.RoomID, t roomToggle) {
	if roomID == "" || a.store == nil || t.get == nil {
		return
	}
	next := !a.roomFlag(roomID, t.get)
	svc := a.matrix
	var work func(context.Context) error
	if remote := a.roomToggleRemoteFn; remote != nil {
		work = func(ctx context.Context) error { return remote(ctx, roomID, t, next) }
	} else if svc != nil && t.remote != nil {
		work = func(ctx context.Context) error { return t.remote(svc, ctx, roomID, next) }
	} else {
		return
	}
	rootCx := a.chatRootScope()
	key := a.roomOpKey(roomID)
	a.beginRoomOp(key)
	end := func() { a.releaseRoomOp(key) }
	if !runScopedOp(rootCx, scopedOpOptions{
		Finally: end,
		Guard:   a.roomOpGuard(key, svc),
		Work:    work,
		OnDone: func(err error) {
			switch {
			case err != nil:
				if t.failed != nil {
					a.showErrorToast(err, t.failed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				}
			case next && t.onToast != nil:
				a.showToast(t.onToast(rootCx))
			case !next && t.offToast != nil:
				a.showToast(t.offToast(rootCx))
			}
		},
	}) {
		end()
	}
}

// adwRoomToggleMenuItem shows the action that sets the flag when it is off
// and the one that clears it when it is on.
func (a *App) adwRoomToggleMenuItem(cx *core.Scope, roomID func() id.RoomID, t roomToggle) core.Node {
	return core.Show{
		When: func() bool { return a.roomFlag(roomID(), t.get) },
		Then: func(cx *core.Scope) core.Node {
			return a.renderMessageMenuAction(cx, a.roomToggleAction(roomID, t, true))
		},
		Else: func(cx *core.Scope) core.Node {
			return a.renderMessageMenuAction(cx, a.roomToggleAction(roomID, t, false))
		},
	}
}

// joinedRoomOr is roomID when the user has joined it, else fallback.
func (a *App) joinedRoomOr(roomID, fallback id.RoomID) id.RoomID {
	if a.roomFlag(roomID, func(*state.Room) bool { return true }) {
		return roomID
	}
	return fallback
}

// roomDMUser returns the other member of a direct room, or "".
func (a *App) roomDMUser(roomID id.RoomID) id.UserID {
	if roomID == "" || a.store == nil {
		return ""
	}
	a.observeRoomList()
	var dm id.UserID
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			dm = r.DMUserID
		}
	})
	return dm
}

func (a *App) isServerNoticeRoom(roomID id.RoomID) bool {
	return a.roomFlag(roomID, func(r *state.Room) bool { return r.IsServerNotice() })
}

// roomNotifyChoice is one room notification level as the menu and the
// details panel show it.
type roomNotifyChoice struct {
	level state.RoomNotifyLevel
	icon  func() *core.SVG
	menu  func(*core.Scope) string
	short func(*core.Scope) string
}

var roomNotifyChoices = []roomNotifyChoice{
	{state.RoomNotifyDefault, lucide.Bell, locales.RoomNotifyDefault, locales.RoomNotifyDefault},
	{state.RoomNotifyAll, lucide.BellRing, locales.RoomNotifyAll, locales.RoomNotifyAllShort},
	{state.RoomNotifyMentions, lucide.AtSign, locales.RoomNotifyMentions, locales.RoomNotifyMentionsShort},
	{state.RoomNotifyMute, lucide.BellOff, locales.RoomNotifyMute, locales.RoomNotifyMute},
}

type pendingRoomNotify struct {
	level    state.RoomNotifyLevel
	inflight int
}

func (a *App) pendingRoomNotifyLevel(roomID id.RoomID) (state.RoomNotifyLevel, bool) {
	p := a.roomNotifyPending.Get(a.roomOpKey(roomID))
	return p.level, p.inflight > 0
}

// roomUpdating reports whether a room setting change is still in flight.
func (a *App) roomUpdating(roomID id.RoomID) bool {
	if _, ok := a.pendingRoomNotifyLevel(roomID); ok {
		return true
	}
	return a.pendingOps.Get(a.roomOpKey(roomID)) > 0
}

func (a *App) roomNotifyLevel(roomID id.RoomID) state.RoomNotifyLevel {
	if roomID == "" || a.store == nil {
		return state.RoomNotifyDefault
	}
	if pending, ok := a.pendingRoomNotifyLevel(roomID); ok {
		return pending
	}
	a.observeRoomList()
	level := state.RoomNotifyDefault
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			level = r.NotifyLevel
		}
	})
	return level
}

func (a *App) setRoomNotifyLevel(cx *core.Scope, roomID id.RoomID, choice roomNotifyChoice) {
	if roomID == "" || a.store == nil || a.roomNotifyLevel(roomID) == choice.level {
		return
	}
	svc := a.matrix
	applyFn := a.setRoomNotifyLevelFn
	if applyFn == nil && svc != nil {
		applyFn = svc.SetRoomNotifyLevel
	}
	if applyFn == nil {
		return
	}
	key := a.roomOpKey(roomID)
	a.roomNotifyPending.Update(key, func(p pendingRoomNotify) pendingRoomNotify {
		return pendingRoomNotify{level: choice.level, inflight: p.inflight + 1}
	})
	end := func() {
		a.roomNotifyPending.Update(key, func(p pendingRoomNotify) pendingRoomNotify {
			if p.inflight--; p.inflight == 0 {
				return pendingRoomNotify{}
			}
			return p
		})
	}
	rootCx := a.chatRootScope()
	if !runScopedOp(rootCx, scopedOpOptions{
		Finally: end,
		Guard:   a.roomOpGuard(key, svc),
		Work: func(ctx context.Context) error {
			return applyFn(ctx, roomID, choice.level)
		},
		OnDone: func(err error) {
			if err != nil {
				a.showErrorToast(err, locales.RoomNotifyUpdateFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				return
			}
			if choice.menu != nil {
				a.showToast(locales.RoomNotifyToast(rootCx, choice.menu(rootCx)))
			}
		},
	}) {
		end()
	}
}

func (a *App) currentRoomNotifyChoice(roomID id.RoomID) roomNotifyChoice {
	level := a.roomNotifyLevel(roomID)
	for _, c := range roomNotifyChoices {
		if c.level == level {
			return c
		}
	}
	return roomNotifyChoices[0]
}

// adwRoomNotifySubmenu renders the room notification levels inside a cascading
// submenu whose trigger icon reflects the room's current notification level.
func (a *App) adwRoomNotifySubmenu(cx *core.Scope, roomID func() id.RoomID) core.Node {
	return a.adwContextMenuSubmenuFunc(
		cx,
		"room-notify",
		func() *core.SVG { return a.currentRoomNotifyChoice(roomID()).icon() },
		func() string { return locales.RoomNotifyMenu(cx) },
		a.adwRoomNotifyMenuItems(cx, roomID),
	)
}

// adwRoomNotifyMenuItems renders the room notification levels as radio items.
func (a *App) adwRoomNotifyMenuItems(cx *core.Scope, roomID func() id.RoomID) core.Node {
	items := make([]core.Node, 0, len(roomNotifyChoices))
	for _, c := range roomNotifyChoices {
		choice := c
		items = append(items, a.adwContextMenuRadioItemFunc(
			choice.icon,
			func() string { return choice.menu(cx) },
			func() bool { return a.roomNotifyLevel(roomID()) == choice.level },
			func() { a.setRoomNotifyLevel(cx, roomID(), choice) },
		))
	}
	return core.Group(items)
}

var roomNotifyOverrideChoices = []struct {
	override config.RoomNotifyOverride
	label    func(*core.Scope) string
}{
	{config.RoomNotifyFollow, locales.RoomNotifyOverrideFollow},
	{config.RoomNotifyMentions, locales.RoomNotifyMentionsShort},
	{config.RoomNotifyOff, locales.RoomNotifyOverrideOff},
}

// adwRoomNotifyRows renders a room's notification settings as segmented
// toggles: the level every device shares, then this device's narrowing.
func (a *App) adwRoomNotifyRows(cx *core.Scope, roomID id.RoomID) []core.Node {
	shared := make([]adwToggleOption, 0, len(roomNotifyChoices))
	for _, c := range roomNotifyChoices {
		choice := c
		shared = append(shared, adwToggleOption{
			LabelFunc: func() string { return choice.short(cx) },
			Active:    func() bool { return a.roomNotifyLevel(roomID) == choice.level },
			OnPress:   func() { a.setRoomNotifyLevel(cx, roomID, choice) },
		})
	}
	local := make([]adwToggleOption, 0, len(roomNotifyOverrideChoices))
	for _, c := range roomNotifyOverrideChoices {
		choice := c
		local = append(local, adwToggleOption{
			LabelFunc: func() string { return choice.label(cx) },
			Active:    func() bool { return a.roomNotifyOverride(roomID) == choice.override },
			OnPress:   func() { a.setRoomNotifyOverride(roomID, choice.override) },
		})
	}
	return []core.Node{
		a.adwInlineToggleRow(cx, func() string { return locales.RoomNotifyAllDevices(cx) }, shared),
		a.adwInlineToggleRow(cx, func() string { return locales.RoomNotifyThisDevice(cx) }, local),
	}
}

func (a *App) adwUserContextMenu(cx *core.Scope, style core.Style, userID func() id.UserID, roomID func() id.RoomID, trigger core.Node) core.Node {
	return a.adwUserContextMenuWithOpen(cx, style, nil, userID, roomID, trigger)
}

func (a *App) adwUserContextMenuWithOpen(cx *core.Scope, style core.Style, onOpenChange func(bool, base.Reason), userID func() id.UserID, roomID func() id.RoomID, trigger core.Node) core.Node {
	return a.adwContextMenu(style, onOpenChange, trigger, core.Dynamic(func(menuCx *core.Scope) core.Node {
		uid := userID()
		if uid == "" {
			return core.Group{}
		}
		var rid id.RoomID
		if roomID != nil {
			rid = roomID()
		}
		self := a.isSelfUser(uid)
		return core.Group{
			a.renderMessageMenuSections(menuCx, a.userMenuSections(cx, uid, rid, self)),
			core.Dynamic(func(*core.Scope) core.Node {
				mod := a.userModeration(rid, uid, self)
				return a.adwUserModerationMenuItems(cx, rid, uid, mod.canEditPL, mod.canKick, mod.canBan, mod.muted, func() string {
					if a.matrix == nil {
						return string(uid)
					}
					return a.matrix.GetUserDetails(context.Background(), uid, rid).DisplayName
				})
			}),
		}
	}))
}

func (a *App) adwUserModerationMenuItems(
	cx *core.Scope,
	rid id.RoomID,
	uid id.UserID,
	canEditPL, canKick, canBan, muted bool,
	resolveName func() string,
) core.Node {
	if !canEditPL && !canKick && !canBan {
		return core.Group{}
	}
	mod := userModeration{canEditPL: canEditPL, canKick: canKick, canBan: canBan, muted: muted}
	actions := a.moderationActions(rid, uid, mod, resolveName, nil)
	var items []core.Node
	for _, section := range resolveMessageMenuSections(actions.sections()) {
		if len(items) > 0 {
			items = append(items, a.adwContextMenuSeparator())
		}
		for _, entry := range section.Entries {
			items = append(items, a.renderMessageMenuAction(cx, entry.Action))
		}
	}
	if len(items) == 1 {
		return core.Group{a.adwContextMenuSeparator(), items[0]}
	}
	return core.Group{
		a.adwContextMenuSeparator(),
		a.adwContextMenuSubmenuFunc(cx, "user-manage", lucide.Shield, func() string { return locales.UserManageMenu(cx) }, items...),
	}
}

// adwUserPillOptions configures an interactive Libadwaita user pill (avatar + name).
type adwUserPillOptions struct {
	TextScale     func() float32
	UserID        func() id.UserID
	RoomID        func() id.RoomID
	FallbackName  func() string
	FallbackAbbr  func() string
	FallbackMXC   func() id.ContentURIString
	FallbackColor func() int
	LabelFormat   func(name string) string
	TestID        string
	Opacity       float32 // optional resting opacity (0 = full); hover restores 1.0
}

const (
	entityPillMaxWidth      = core.Points(160)
	entityPillTextMaxWidth  = core.Points(130)
	entityPillAvatarSize    = core.Points(16)
	entityPillCapsuleRadius = core.Points(999)
	entityPillSpaceRadius   = core.Points(6) // concentric with 16pt space icon (radius 4)
	spacePillAvatarRadius   = core.Points(4)
	replyUserPillOpacity    = float32(0.85)
)

type adwEntityPillOptions struct {
	TextScale   func() float32
	TestID      string
	LabelFunc   func() string
	Tooltip     func() string
	OnPress     func()
	TextFunc    func() string
	RoundedRect func() bool // rounded rectangle matching small space icon instead of capsule
	Leading     core.Node
	Trailing    core.Node
	Opacity     float32
	Active      func() bool
}

// adwEntityPill renders the shared interactive pill chrome used by user, room,
// and space pills (16pt leading avatar/icon + truncated label, 160pt max).
func (a *App) adwEntityPill(opts adwEntityPillOptions) core.Node {
	return core.View{
		TestID:    opts.TestID,
		LabelFunc: opts.LabelFunc,
		Tooltip:   a.tooltipFunc(opts.Tooltip),
		Role:      core.RoleButton,
		OnPress: func(core.PressEvent) {
			if opts.OnPress != nil {
				opts.OnPress()
			}
		},
		StyleFunc: func() core.Style {
			radius := uiPt(entityPillCapsuleRadius)
			if opts.RoundedRect != nil && opts.RoundedRect() {
				radius = uiPt(entityPillSpaceRadius)
			}
			active := opts.Active != nil && opts.Active()
			bg := theme.ColorFill
			if active {
				bg = theme.ColorFillStrong
			}
			hover := core.Style{Background: theme.ColorFillStrong}
			st := core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(4),
				MaxWidth:     core.Pt(uiPt(entityPillMaxWidth)),
				Padding:      core.Edges{Left: uiPt(3), Top: 1, Right: uiPt(7), Bottom: 1},
				CornerRadius: radius,
				Overflow:     core.Hidden,
				Background:   bg,
				Cursor:       core.CursorPointer,
			}
			if opts.Opacity > 0 && opts.Opacity < 1 {
				if active {
					st.Opacity = core.Alpha(1)
				} else {
					st.Opacity = core.Alpha(opts.Opacity)
					hover.Opacity = core.Alpha(1)
				}
			}
			st.Hover = &hover
			return st
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{opts.Leading},
			},
			core.Text{
				ContentFunc: opts.TextFunc,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					scale := float32(1)
					if opts.TextScale != nil {
						scale = opts.TextScale()
					}
					return core.Style{
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						MaxWidth:   core.Pt(uiPt(entityPillTextMaxWidth)),
						FontSize:   scalePt(uiPt(13), scale),
						LineHeight: max(uiPt(16), scalePt(uiPt(16), scale)),
						FontWeight: core.FontWeightSemibold,
						Color:      theme.ColorText,
					}
				},
			},
			opts.Trailing,
		},
	}
}

type resolvedUserPill struct {
	roomID   id.RoomID
	userID   id.UserID
	name     string
	abbr     string
	mxc      id.ContentURIString
	colorIdx int
}

func (a *App) userPillDisplay(cx *core.Scope, opts adwUserPillOptions) *core.Memo[resolvedUserPill] {
	return core.NewMemo(cx, func() resolvedUserPill {
		a.observeMembers()
		a.observeActiveTimeline()
		a.observeAccountState()
		var user resolvedUserPill
		if opts.UserID != nil {
			user.userID = opts.UserID()
		}
		if opts.RoomID != nil {
			user.roomID = opts.RoomID()
		} else if a.selectedRoom != nil {
			user.roomID = a.selectedRoom.Get()
		}
		if opts.FallbackName != nil {
			user.name = opts.FallbackName()
		}
		if opts.FallbackAbbr != nil {
			user.abbr = opts.FallbackAbbr()
		}
		if opts.FallbackMXC != nil {
			user.mxc = opts.FallbackMXC()
		}
		if opts.FallbackColor != nil {
			user.colorIdx = opts.FallbackColor()
		} else {
			user.colorIdx = state.ColorIndexFor(string(user.userID))
		}
		if a.store != nil && user.userID != "" {
			a.store.WithRLock(user.resolveLocked)
		}
		if user.name == "" {
			user.name = string(user.userID)
		}
		if user.abbr == "" {
			user.abbr = state.AbbrFor(user.name)
		}
		return user
	})
}

func (user *resolvedUserPill) resolveLocked(st *state.Store) {
	if user.roomID != "" {
		for _, member := range st.Members[user.roomID] {
			if member.UserID == user.userID {
				user.name = cmp.Or(member.DisplayName, user.name)
				user.mxc = cmp.Or(member.AvatarMXC, user.mxc)
				user.abbr = cmp.Or(member.Abbr, user.abbr)
				user.colorIdx = member.ColorIndex
				return
			}
		}
		if timeline := st.Timelines[user.roomID]; timeline != nil {
			for i := len(timeline) - 1; i >= 0; i-- {
				if msg := timeline[i]; msg != nil && msg.Sender == user.userID {
					user.name = cmp.Or(msg.SenderName, user.name)
					user.mxc = cmp.Or(msg.SenderAvatarMXC, user.mxc)
					user.abbr = cmp.Or(msg.SenderAbbr, user.abbr)
					user.colorIdx = msg.SenderColorIdx
					return
				}
			}
		}
	}
	needsName := func() bool { return user.name == "" || user.name == string(user.userID) }
	if st.Account.UserID == user.userID {
		if needsName() {
			user.name = cmp.Or(st.Account.DisplayName, user.name)
		}
		user.mxc = cmp.Or(user.mxc, st.Account.AvatarMXC)
	}
	if !needsName() && user.mxc != "" {
		return
	}
	for _, members := range st.Members {
		for _, member := range members {
			if member.UserID == user.userID {
				if needsName() {
					user.name = cmp.Or(member.DisplayName, user.name)
				}
				user.mxc = cmp.Or(user.mxc, member.AvatarMXC)
				user.abbr = cmp.Or(user.abbr, member.Abbr)
				return
			}
		}
	}
}

// adwUserPill renders a unified interactive user pill with a 16pt avatar and
// display name. Left-click opens User Details; right-click opens the shared
// user context menu (User Details, Direct Chat, Mention, Copy User ID).
func (a *App) adwUserPill(cx *core.Scope, opts adwUserPillOptions) core.Node {
	display := a.userPillDisplay(cx, opts)
	menuOpen := core.NewSignal(cx, false)
	pill := a.adwEntityPill(adwEntityPillOptions{
		TextScale: opts.TextScale,
		TestID:    opts.TestID,
		Opacity:   opts.Opacity,
		Active:    menuOpen.Get,
		LabelFunc: func() string {
			name := display.Get().name
			if opts.LabelFormat != nil {
				return opts.LabelFormat(name)
			}
			return name
		},
		Tooltip: func() string {
			user := display.Get()
			if user.name != "" && user.userID != "" && user.name != string(user.userID) {
				return user.name + "\n" + string(user.userID)
			}
			return string(user.userID)
		},
		OnPress: func() {
			user := display.Get()
			a.openUserDetails(cx, user.userID, user.roomID)
		},
		TextFunc: func() string { return display.Get().name },
		Leading: a.adwAvatar(
			cx,
			func() id.ContentURIString { return display.Get().mxc },
			func() string { return display.Get().abbr },
			func() int { return display.Get().colorIdx },
			uiPt(entityPillAvatarSize),
			uiPt(entityPillCapsuleRadius),
			uiPt(8),
		),
	})
	return a.adwUserContextMenuWithOpen(
		cx,
		core.Style{MaxWidth: core.Pt(uiPt(entityPillMaxWidth)), FlexShrink: core.NoShrink},
		func(open bool, _ base.Reason) { menuOpen.Set(open) },
		func() id.UserID { return display.Get().userID },
		func() id.RoomID { return display.Get().roomID },
		pill,
	)
}

// adwRoomPillOptions configures an interactive Libadwaita room or space pill.
type adwRoomPillOptions struct {
	BeforeOpen    func()
	TextScale     func() float32
	OnRemove      func()
	Target        func() string // Matrix room/space alias (#alias:server) or room ID (!id:server)
	FallbackLabel func() string
	LabelFormat   func(name string) string
	TestID        string
	// EventID turns the pill into a link to that message in the room.
	EventID id.EventID
	// Via lists servers to join through when the target is not joined.
	Via []string
}

type resolvedRoomPill struct {
	known     bool
	left      bool
	roomID    id.RoomID
	alias     id.RoomAlias
	isSpace   bool
	favourite bool
	name      string
	abbr      string
	mxc       id.ContentURIString
	colorIdx  int
	target    string
}

// resolveRoomTarget looks up target, a room alias or ID, among the rooms the
// user is in or has left, and names it fallbackName when it is unknown.
func (a *App) resolveRoomTarget(target, fallbackName string) resolvedRoomPill {
	a.observeRoomList()
	target = strings.TrimSpace(target)
	res := resolvedRoomPill{
		target:   target,
		colorIdx: state.ColorIndexFor(target),
	}
	res.name = strings.TrimSpace(fallbackName)
	if strings.HasPrefix(target, "#") {
		res.alias = id.RoomAlias(target)
	} else if strings.HasPrefix(target, "!") {
		res.roomID = id.RoomID(target)
	}

	if a.store != nil && target != "" {
		a.store.WithRLock(func(st *state.Store) {
			r := st.TimelineRoomLocked(res.roomID)
			if r == nil && res.alias != "" {
				for _, candidate := range st.Rooms {
					if candidate != nil && strings.EqualFold(string(candidate.CanonicalAlias), target) {
						r = candidate
						break
					}
				}
				if r == nil {
					for _, candidate := range st.LeftRooms {
						if candidate != nil && strings.EqualFold(string(candidate.CanonicalAlias), target) {
							r = &candidate.Room
							break
						}
					}
				}
			}
			if r == nil {
				return
			}
			res.known = true
			res.left = st.LeftRooms[r.ID] != nil
			res.favourite = r.IsFavourite()
			res.roomID = r.ID
			res.alias = r.CanonicalAlias
			res.isSpace = r.IsSpace
			res.name = r.Name
			res.abbr = r.Abbr
			res.mxc = r.AvatarMXC
			res.colorIdx = r.ColorIndex
		})
	}

	if res.name == "" {
		res.name = target
	}
	if res.abbr == "" {
		res.abbr = state.AbbrFor(res.name)
	}
	return res
}

// openRoomTarget opens target, a room alias or ID: a known room or space
// directly, at eventID when set, else a preview that joins through via.
func (a *App) openRoomTarget(cx *core.Scope, target string, eventID id.EventID, via []string) {
	a.openResolvedRoomTarget(cx, a.resolveRoomTarget(target, ""), eventID, via)
}

func (a *App) openResolvedRoomTarget(cx *core.Scope, r resolvedRoomPill, eventID id.EventID, via []string) {
	if a.detailsRoom != nil && a.detailsRoom.Get() != "" {
		a.detailsRoom.Set("")
	}
	if r.known && r.roomID != "" {
		switch {
		case r.isSpace && !r.left:
			a.navigateSpace(r.roomID)
		case eventID != "":
			a.jumpToMessage(r.roomID, eventID)
		default:
			a.navigateRoom(r.roomID)
		}
		return
	}
	if r.target != "" {
		a.openUnjoinedTarget(cx, r.target, via)
	}
}

func (a *App) roomPillDisplay(cx *core.Scope, opts adwRoomPillOptions) *core.Memo[resolvedRoomPill] {
	return core.NewMemo(cx, func() resolvedRoomPill {
		var target, fallback string
		if opts.Target != nil {
			target = opts.Target()
		}
		if opts.FallbackLabel != nil {
			fallback = opts.FallbackLabel()
		}
		return a.resolveRoomTarget(target, fallback)
	})
}

// adwRoomPill renders a unified interactive room or space pill matching
// adwUserPill (16pt avatar or neutral # badge + truncated name, 160pt max).
// Left-click opens a known room/space (jumping to EventID when set) or opens
// Join Room pre-filled for an unjoined target; right-click opens the
// room/space context menu.
func (a *App) adwRoomPill(cx *core.Scope, opts adwRoomPillOptions) core.Node {
	display := a.roomPillDisplay(cx, opts)
	openTarget := func(jump bool) {
		room := display.Get()
		if opts.BeforeOpen != nil {
			opts.BeforeOpen()
		}
		var eventID id.EventID
		if jump {
			eventID = opts.EventID
		}
		a.openResolvedRoomTarget(cx, room, eventID, opts.Via)
	}
	avatar := func(cx *core.Scope, radius core.Points) core.Node {
		return a.adwAvatar(
			cx,
			func() id.ContentURIString { return display.Get().mxc },
			func() string { return display.Get().abbr },
			func() int { return display.Get().colorIdx },
			uiPt(entityPillAvatarSize), uiPt(radius), uiPt(8),
		)
	}

	// displayName is the visible pill text: an explicit LabelFormat wins,
	// otherwise the room name, or "Message in <room>" for message links.
	displayName := func(r resolvedRoomPill) string {
		if opts.LabelFormat != nil {
			return opts.LabelFormat(r.name)
		}
		if opts.EventID != "" {
			return locales.RoomMessageLabel(cx, r.name)
		}
		return r.name
	}

	var trailing core.Node
	if opts.OnRemove != nil {
		label := func() string { return locales.RoomPillRemove(cx, displayName(display.Get())) }
		trailing = core.View{
			Role:      core.RoleButton,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			OnPress:   func(core.PressEvent) { opts.OnRemove() },
			Style: core.Style{
				Width: core.Pt(uiPt(16)), Height: core.Pt(uiPt(16)), FlexShrink: core.NoShrink,
				CornerRadius: uiPt(entityPillCapsuleRadius), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
				Hover: &core.Style{Background: theme.ColorHover},
			},
			Children: []core.Node{core.Icon{
				SVG:   lucide.X(),
				Style: core.Style{FontSize: uiPt(12), Color: theme.ColorTextSecondary},
			}},
		}
	}
	pill := a.adwEntityPill(adwEntityPillOptions{
		Trailing:  trailing,
		TextScale: opts.TextScale,
		TestID:    opts.TestID,
		LabelFunc: func() string {
			r := display.Get()
			if opts.LabelFormat != nil {
				return opts.LabelFormat(r.name)
			}
			if opts.EventID != "" {
				return displayName(r)
			}
			if r.isSpace {
				return locales.SpaceLabel(cx, r.name)
			}
			return locales.RoomLabel(cx, r.name)
		},
		Tooltip: func() string {
			r := display.Get()
			if r.known {
				idLine := string(r.alias)
				if idLine == "" {
					idLine = string(r.roomID)
				}
				title := r.name
				if r.isSpace {
					title = locales.SpaceNameWithKind(cx, r.name)
				}
				if idLine != "" && idLine != r.name {
					return title + "\n" + idLine
				}
				return title
			}
			if r.target != "" {
				return locales.RoomClickToJoin(cx, r.target)
			}
			return r.name
		},
		OnPress:  func() { openTarget(true) },
		TextFunc: func() string { return displayName(display.Get()) },
		RoundedRect: func() bool {
			r := display.Get()
			return r.known && r.isSpace
		},
		Leading: core.Show{
			When: func() bool { return display.Get().known },
			Then: func(cx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return display.Get().isSpace },
					Then: func(cx *core.Scope) core.Node { return avatar(cx, spacePillAvatarRadius) },
					Else: func(cx *core.Scope) core.Node { return avatar(cx, entityPillCapsuleRadius) },
				}
			},
			Else: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Width:          core.Pt(uiPt(entityPillAvatarSize)),
						Height:         core.Pt(uiPt(entityPillAvatarSize)),
						CornerRadius:   uiPt(entityPillCapsuleRadius),
						Background:     theme.ColorFillStrong,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Icon{
							SVG:   lucide.Hash(),
							Style: core.Style{FontSize: uiPt(10), Color: theme.ColorTextSecondary},
						},
					},
				}
			},
		},
	})

	return a.adwContextMenu(
		core.Style{MaxWidth: core.Pt(uiPt(entityPillMaxWidth)), FlexShrink: core.NoShrink},
		nil,
		pill,
		core.Dynamic(func(menuCx *core.Scope) core.Node {
			return a.renderMessageMenuSections(menuCx, a.roomMenuSections(display.Get(), opts.EventID, openTarget))
		}),
	)
}

// linkCustomSpan renders the custom nodes rewriteDocumentLinks makes: pills,
// emoticons and links. msgAt, when set, is the message holding them, and a
// link tells hoveredLink, when set, whether the pointer is on it, for the
// context menu around the text.
func (a *App) linkCustomSpan(cx *core.Scope, c textview.Custom, msgAt func() *state.Message, hoveredLink *core.Signal[string]) core.Span {
	if c.Name == "spaced_text" {
		return a.spacedMessageSpan(c.Text)
	}
	textScale := func() float32 {
		if msgAt == nil {
			return 1
		}
		return a.chatTextScaleFactor()
	}
	roomIDFn := func() id.RoomID {
		if msgAt != nil {
			if m := msgAt(); m != nil && m.RoomID != "" {
				return m.RoomID
			}
		}
		return a.selectedRoom.Get()
	}
	wrapInlineAttachment := func(child core.Node) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{PointerEvents: a.messageContentPointerEvents()}
			},
			Children: []core.Node{child},
		}
	}
	if c.Name == "mx_mention" {
		uid := id.UserID(c.Attributes["user_id"])
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if fallbackLabel == "" {
			fallbackLabel = string(uid)
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: wrapInlineAttachment(a.adwUserPill(cx, adwUserPillOptions{
				TextScale:    textScale,
				UserID:       func() id.UserID { return uid },
				RoomID:       roomIDFn,
				FallbackName: func() string { return fallbackLabel },
				LabelFormat:  func(name string) string { return locales.MsgMentionLabel(cx, name) },
			})),
		}
	}
	if c.Name == "mx_emote_actor" {
		uid := id.UserID(c.Attributes["user_id"])
		fallbackLabel := c.Text
		actorRoomFn := roomIDFn
		if from := id.RoomID(c.Attributes["room_id"]); from != "" {
			actorRoomFn = func() id.RoomID { return a.joinedRoomOr(from, roomIDFn()) }
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: wrapInlineAttachment(a.adwUserPill(cx, adwUserPillOptions{
				TextScale:    textScale,
				UserID:       func() id.UserID { return uid },
				RoomID:       actorRoomFn,
				FallbackName: func() string { return fallbackLabel },
			})),
		}
	}
	if c.Name == "mx_room" {
		target := strings.TrimSpace(c.Attributes["target"])
		eventID := id.EventID(c.Attributes["event_id"])
		var via []string
		if v := c.Attributes["via"]; v != "" {
			via = strings.Split(v, ",")
		}
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if _, isLink := mxlink.Parse(fallbackLabel); fallbackLabel == "" || isLink || eventID != "" {
			fallbackLabel = target
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: wrapInlineAttachment(a.adwRoomPill(cx, adwRoomPillOptions{
				TextScale:     textScale,
				Target:        func() string { return target },
				FallbackLabel: func() string { return fallbackLabel },
				EventID:       eventID,
				Via:           via,
			})),
		}
	}
	if c.Name == "mx_emoticon" || c.Name == "mx_image" {
		return a.inlineImageSpan(cx, c, msgAt, textScale)
	}
	if c.Name != "link" {
		return core.Span{Content: c.Text}
	}
	rawURL := c.Attributes["url"]
	label := c.Text
	if label == "" {
		label = rawURL
	}
	opens := isSafeExternalURL(rawURL)
	span := core.Span{
		Content: label,
		Tooltip: a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), rawURL) }),
	}
	if !opens {
		// Invalid links keep the text color and only a dotted underline.
		span.Style = core.Style{
			TextDecoration:      core.TextDecorationUnderline,
			TextDecorationStyle: core.DecorationDotted,
			TextDecorationColor: theme.ColorTextSecondary,
		}
	} else {
		span.Style = core.Style{
			Color:          theme.ColorAccent,
			TextDecoration: core.TextDecorationUnderline,
			Cursor:         core.CursorPointer,
			Hover:          &core.Style{Opacity: core.Alpha(0.82)},
		}
		span.OnPress = func(e core.PressEvent) {
			if a.hasSelectedMessagesUntracked() {
				if e.Pointer == core.PointerTouch {
					if m := msgAt(); m != nil && m.EventID != "" {
						a.toggleMessageSelection(m.EventID)
					}
				}
				return
			}
			a.openMessageLink(cx, label, rawURL)
		}
	}
	if hoveredLink != nil {
		span.OnMouseEnter = func(core.MouseEvent) { hoveredLink.Set(rawURL) }
		span.OnMouseLeave = func(core.MouseEvent) { hoveredLink.Set("") }
	}
	return span
}

// inlineEmoticonEdge is the edge of a custom emoticon in a line of text, and
// inlineHTMLImageMaxEdge bounds any other image a formatted body inlines.
const (
	inlineEmoticonEdge     core.Points = 24
	inlineHTMLImageMaxEdge core.Points = 240
)

// inlineImageSpan renders an image a formatted body inlines: a custom
// emoticon at the text's size, or another image at the size it asks for
// within inlineHTMLImageMaxEdge. In a message whose media previews are
// hidden it is not fetched, and pressing its placeholder reveals the
// message's media.
func (a *App) inlineImageSpan(cx *core.Scope, c textview.Custom, msgAt func() *state.Message, textScale func() float32) core.Span {
	mxc := id.ContentURIString(c.Attributes["src"])
	alt := c.Attributes["alt"]
	if alt == "" {
		alt = c.Text
	}
	tip := c.Attributes["title"]
	if tip == "" {
		tip = alt
	}
	shown := func() bool { return msgAt == nil || a.mediaShown(msgAt()) }
	emoticon := c.Name == "mx_emoticon"
	width, height := inlineEmoticonEdge, inlineEmoticonEdge
	if !emoticon {
		width, height = inlineHTMLImageBox(c.Attributes["width"], c.Attributes["height"])
	}
	picture := a.trackMedia(cx, func() media.Ref {
		if !shown() {
			return media.Ref{}
		}
		if emoticon {
			return media.Ref{MXC: mxc, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
		}
		return media.Ref{MXC: mxc, Use: media.Inline, Size: inlineImageMaxEdge}
	}, nil)
	iconSize := func() core.Points { return scalePt(uiPt(15), textScale()) }
	icon := func(svg *core.SVG) core.Node {
		return core.Icon{
			SVG: svg,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: iconSize(), Color: theme.ColorTextMuted}
			},
		}
	}
	attachment := core.View{
		LabelFunc: func() string {
			if !shown() {
				return locales.MediaShowHidden(cx)
			}
			return alt
		},
		Tooltip: a.tooltip(tip),
		OnPress: func(core.PressEvent) {
			if !shown() {
				a.revealMedia(msgAt())
			}
		},
		StyleFunc: func() core.Style {
			s := core.Style{
				Width:          core.Pt(scalePt(uiPt(width), textScale())),
				Height:         core.Pt(scalePt(uiPt(height), textScale())),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
			if !shown() {
				s.Cursor = core.CursorPointer
			}
			return s
		},
		Children: []core.Node{core.Show{
			When: shown,
			Then: func(*core.Scope) core.Node {
				return picture.View(mediaViewSpec{
					Fit:         core.Contain,
					Style:       fillBox,
					Failed:      a.mediaFailedIconFunc(iconSize),
					Placeholder: func(*core.Scope) core.Node { return icon(lucide.Image()) },
				})
			},
			Else: func(*core.Scope) core.Node { return icon(lucide.EyeOff()) },
		}},
	}
	return core.Span{
		Content:    alt,
		Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
		Attachment: attachment,
	}
}

// inlineHTMLImageBox is the box of an inlined image that asks for width and
// height in points: that size scaled down to inlineHTMLImageMaxEdge, a
// square of the one edge given, or a square of the emoticon edge.
func inlineHTMLImageBox(width, height string) (core.Points, core.Points) {
	w, _ := strconv.ParseFloat(width, 32)
	h, _ := strconv.ParseFloat(height, 32)
	switch {
	case w <= 0 && h <= 0:
		return inlineEmoticonEdge, inlineEmoticonEdge
	case w <= 0:
		w = h
	case h <= 0:
		h = w
	}
	if longest := max(w, h); longest > float64(inlineHTMLImageMaxEdge) {
		scale := float64(inlineHTMLImageMaxEdge) / longest
		w, h = w*scale, h*scale
	}
	return core.Points(w), core.Points(h)
}

// linkMenuItems returns the context menu items for the link url returns,
// shown while it returns one.
func (a *App) linkMenuItems(url func() string) []core.Node {
	return []core.Node{
		core.Show{
			When: func() bool { return isSafeExternalURL(url()) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ExternalLink, func() string { return formatLinkMenuOpenLabel(locales.For(menuCx), url()) }, func() {
					menuCx.OpenURL(url(), nil)
				})
			},
		},
		core.Show{
			When: func() bool { return url() != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyLink(menuCx) }, func() {
					menuCx.SetClipboard(url())
					a.showToast(locales.MsgCopiedLink(menuCx))
				})
			},
		},
	}
}

// adwLinkContextMenu wraps trigger, a text whose links report the one
// under the pointer to hoveredLink, in a menu for the link a secondary
// click lands on; elsewhere the click opens nothing.
func (a *App) adwLinkContextMenu(cx *core.Scope, trigger core.Node, hoveredLink *core.Signal[string]) core.Node {
	open := core.NewSignal(cx, false)
	menuLink := core.NewSignal(cx, "")
	menu := a.adwContextMenu(core.Style{}, func(o bool, _ base.Reason) {
		if o {
			link := hoveredLink.Get()
			if link == "" {
				return
			}
			menuLink.Set(link)
		}
		open.Set(o)
	}, trigger, a.linkMenuItems(menuLink.Get)...)
	menu.Open = open.Get
	return menu
}

func (a *App) roomPinnedMessages(roomID id.RoomID) []state.PinnedMessage {
	if roomID == "" || a.store == nil {
		return nil
	}
	a.observeActiveTimeline()
	var out []state.PinnedMessage
	a.store.WithRLock(func(st *state.Store) {
		if ps := st.PinnedMessages[roomID]; len(ps) > 0 {
			out = append([]state.PinnedMessage(nil), ps...)
		}
	})
	return out
}

// splitRoomPins separates the active server notices of the server notices room
// from the pins the normal pinned bar shows.
func (a *App) splitRoomPins(roomID id.RoomID) (pinned, notices []state.PinnedMessage) {
	pins := a.roomPinnedMessages(roomID)
	if !a.isServerNoticeRoom(roomID) {
		return pins, nil
	}
	for _, p := range pins {
		if p.ServerNotice != nil {
			notices = append(notices, p)
		} else {
			pinned = append(pinned, p)
		}
	}
	return pinned, notices
}

func (a *App) isMessagePinned(roomID id.RoomID, eventID id.EventID) bool {
	if roomID == "" || eventID == "" {
		return false
	}
	for _, p := range a.roomPinnedMessages(roomID) {
		if p.EventID == eventID {
			return true
		}
	}
	return false
}

func (a *App) canPinInRoom(roomID id.RoomID) bool {
	if roomID == "" {
		return false
	}
	if a.matrix == nil {
		return true
	}
	return a.matrix.CanPinMessages(context.Background(), roomID)
}

func (a *App) togglePinMessage(roomID id.RoomID, eventID id.EventID) {
	if roomID == "" || eventID == "" {
		return
	}
	pinned := a.isMessagePinned(roomID, eventID)
	svc := a.matrix
	var work func(context.Context) error
	if remote := a.pinMessageFn; remote != nil {
		work = func(ctx context.Context) error { return remote(ctx, roomID, eventID, !pinned) }
	} else if svc != nil {
		apply := svc.PinMessage
		if pinned {
			apply = svc.UnpinMessage
		}
		work = func(ctx context.Context) error { return apply(ctx, roomID, eventID) }
	} else {
		return
	}
	op := pinOp(eventID)
	if a.messageOpRunning(op) {
		return
	}
	rootCx := a.chatRootScope()
	end := a.beginMessageOp(op)
	if !runScopedOp(rootCx, scopedOpOptions{
		Finally: end,
		Guard:   a.sameMatrix(svc),
		Work:    work,
		OnDone: func(err error) {
			if err != nil {
				a.showErrorToast(err, locales.ChatPinUpdateFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				return
			}
			if pinned {
				a.showToast(locales.ChatMessageUnpinned(rootCx))
			} else {
				a.showToast(locales.ChatMessagePinned(rootCx))
			}
		},
	}) {
		end()
	}
}
