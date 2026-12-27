// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// messageSenderAvatar renders the clickable sender avatar of a message group.
func (a *App) messageSenderAvatar(cx *core.Scope, headFn func() chatHeadSnapshot) core.Node {
	senderIDFn := func() id.UserID { return headFn().Sender }
	msgRoomIDFn := func() id.RoomID { return headFn().RoomID }
	return a.adwUserContextMenu(
		cx,
		core.Style{},
		senderIDFn,
		msgRoomIDFn,
		core.View{
			LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
			OnPress: func(core.PressEvent) {
				if h := headFn(); h.Sender != "" {
					a.openUserDetails(cx, h.Sender, h.RoomID)
				}
			},
			Style: core.Style{
				CornerRadius: uiPt(999),
				Hover:        &core.Style{Opacity: core.Alpha(0.88)},
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return headFn().ProfileBadge },
					Then: func(badgeCx *core.Scope) core.Node {
						return withTestID(core.View{
							Style: core.Style{
								Width:      core.Pt(uiPt(messageAvatarSize)),
								Height:     core.Pt(uiPt(messageAvatarSize)),
								Position:   core.Relative,
								FlexShrink: core.NoShrink,
							},
							Children: []core.Node{
								a.adwAvatar(
									badgeCx,
									func() id.ContentURIString { return headFn().AvatarMXC },
									func() string { return headFn().Abbr },
									func() int { return headFn().ColorIdx },
									uiPt(messageAvatarSize), uiPt(999), uiPt(14),
								),
								a.adwAvatarBadge(
									badgeCx,
									func() id.ContentURIString { return headFn().AccountAvatarMXC },
									func() string { return headFn().AccountAbbr },
									func() int { return headFn().AccountColorIdx },
									uiPt(16),
									func() core.Color { return a.roles().View },
									nil,
								),
							},
						}, "pmp-original-avatar")
					},
					Else: func(normCx *core.Scope) core.Node {
						return a.adwAvatarWithPresence(
							normCx,
							senderIDFn,
							func() id.ContentURIString { return headFn().AvatarMXC },
							func() string { return headFn().Abbr },
							func() int { return headFn().ColorIdx },
							uiPt(messageAvatarSize), uiPt(14),
							func() core.Color { return a.roles().View },
						)
					},
				},
			},
		},
	)
}

// messageGroupAvatarGutter positions a message group's sender avatar in the
// left gutter aligned with avatarTop. When sticky is true, the avatar sticks
// while scrolling through tall message groups.
func (a *App) messageGroupAvatarGutter(
	cx *core.Scope,
	avatarTop func() core.Points,
	leftInset func() core.Points,
	sticky bool,
	headFn func() chatHeadSnapshot,
) core.Node {
	child := a.messageSenderAvatar(cx, headFn)
	if sticky {
		child = core.View{
			TestIDFunc: func() string {
				if k := headFn().HeadKey; k != "" {
					return "sticky-avatar:" + k
				}
				return ""
			},
			Style: core.Style{
				Position: core.Sticky,
				Top:      core.Pt(uiPt(chatAvatarStickyInset)),
			},
			Children: []core.Node{child},
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			left := uiPt(messageRowPadLeft)
			if leftInset != nil {
				left = leftInset()
			}
			st := core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(avatarTop()),
				Bottom:        core.Pt(uiPt(messageRowPadBottom)),
				Left:          core.Pt(left),
				Width:         core.Pt(uiPt(messageAvatarSize)),
				PointerEvents: core.PointerEventsBoxNone,
			}
			// In selection mode the avatar is part of the selectable row.
			if a.hasSelectedMessages() {
				st.PointerEvents = core.PointerEventsNone
			}
			return st
		},
		Children: []core.Node{child},
	}
}
