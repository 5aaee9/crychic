// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) leftActorLabel(lr state.LeftRoom) string {
	if lr.Sender == "" {
		return ""
	}
	if a.store != nil {
		var name string
		a.store.WithRLock(func(st *state.Store) {
			for _, mem := range st.Members[lr.ID] {
				if mem.UserID == lr.Sender && mem.DisplayName != "" {
					name = mem.DisplayName
					return
				}
			}
		})
		if name != "" {
			return name
		}
	}
	return string(lr.Sender)
}

func (a *App) leftRoomWasKicked(lr state.LeftRoom) bool {
	if lr.Membership != event.MembershipLeave || lr.Sender == "" {
		return false
	}
	selfID := a.selfUserID()
	return selfID != "" && lr.Sender != selfID
}

func (a *App) leftRowStatusText(cx *core.Scope, lr state.LeftRoom) string {
	switch {
	case lr.Membership == event.MembershipBan:
		return locales.LeftRowStatusBanned(cx)
	case a.leftRoomWasKicked(lr):
		return locales.LeftRowStatusKicked(cx)
	default:
		return locales.LeftRowStatusLeft(cx)
	}
}

func (a *App) leftBannerHeading(cx *core.Scope, lr state.LeftRoom) string {
	switch {
	case lr.Membership == event.MembershipBan:
		if actor := a.leftActorLabel(lr); actor != "" {
			return locales.LeftBannerBannedBy(cx, actor)
		}
		return locales.LeftBannerBanned(cx)
	case a.leftRoomWasKicked(lr):
		if actor := a.leftActorLabel(lr); actor != "" {
			return locales.LeftBannerKickedBy(cx, actor)
		}
		return locales.LeftBannerKicked(cx)
	case lr.IsSpace:
		return locales.LeftBannerLeftSpace(cx)
	default:
		return locales.LeftBannerLeftRoom(cx)
	}
}

func (a *App) leftBannerIcon(lr state.LeftRoom) *core.SVG {
	switch {
	case lr.Membership == event.MembershipBan:
		return lucide.Ban()
	case a.leftRoomWasKicked(lr):
		return lucide.UserMinus()
	default:
		return lucide.LogOut()
	}
}

// leftRoomRow renders one archived left room or space in the Home sidebar.
func (a *App) leftRoomRow(cx *core.Scope, item func() state.LeftRoom) core.Node {
	isSelected := func() bool {
		return a.selectedInvite.Get() == "" && a.listSelectedRoom() == item().ID
	}
	avatarRadius := uiPt(core.Points(999))
	if core.Untracked(cx, func() bool { return item().IsSpace }) {
		avatarRadius = uiPt(8)
	}
	textStyle := func(size, height core.Points) core.Style {
		return core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinWidth:   core.Pt(0),
			Height:     core.Pt(height * core.Points(cx.Env().FontScale())),
			FontSize:   size,
		}
	}

	row := core.View{
		TestID: "left-room-row",
		OnPress: func(core.PressEvent) {
			lr := item()
			if lr.IsSpace {
				a.openDetails(cx, lr.ID)
				return
			}
			a.openRoom(lr.ID)
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if isSelected() {
				bg = p.Active
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(11),
				Padding:      edgesXY(uiPt(10), uiPt(8)),
				CornerRadius: uiPt(9),
				Background:   bg,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pt(uiPt(40)),
					Height:     core.Pt(uiPt(40)),
					FlexShrink: core.NoShrink,
					Opacity:    core.Alpha(0.75),
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(40), avatarRadius, uiPt(15),
					),
				},
			},
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					Gap:        uiPt(2),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									lr := item()
									if lr.Name != "" {
										return lr.Name
									}
									return string(lr.ID)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									s := textStyle(uiPt(14.5), uiPt(22))
									s.Color = a.roles().TextSecondary
									s.FontWeight = core.FontWeightMedium
									if isSelected() {
										s.Color = a.roles().Text
										s.FontWeight = core.FontWeightSemibold
									}
									return s
								},
							},
							core.Show{
								When: func() bool {
									lr := item()
									return !lr.LeftAt.IsZero() || !lr.SortingTimestamp.IsZero()
								},
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string {
											lr := item()
											ts := lr.LeftAt
											if ts.IsZero() {
												ts = lr.SortingTimestamp
											}
											return formatSidebarTimestamp(locales.For(cx), ts)
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexShrink: core.NoShrink,
												FontSize:   uiPt(11),
												Color:      a.roles().TextSubtle,
											}
										},
									}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string {
							lr := item()
							status := a.leftRowStatusText(cx, lr)
							if r := strings.TrimSpace(lr.Reason); r != "" {
								return status + " · " + r
							}
							return status
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							s := textStyle(uiPt(12.5), uiPt(19))
							s.Color = a.roles().TextSubtle
							return s
						},
					},
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwContextMenuItemFunc(lucide.Info, func() string {
			if item().IsSpace {
				return locales.SpaceDetails(cx)
			}
			return locales.RoomDetails(cx)
		}, func() {
			if rid := item().ID; rid != "" {
				a.openDetails(cx, rid)
			}
		}),
		a.adwContextMenuItemFunc(lucide.Copy, func() string {
			if item().IsSpace {
				return locales.SpaceCopyID(cx)
			}
			return locales.RoomCopyID(cx)
		}, func() {
			lr := item()
			if lr.ID == "" {
				return
			}
			cx.SetClipboard(string(lr.ID))
			if lr.IsSpace {
				a.showToast(locales.SpaceCopiedID(cx))
			} else {
				a.showToast(locales.RoomCopiedID(cx))
			}
		}),
		core.Show{
			When: func() bool { return item().Membership != event.MembershipBan },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.LogIn, func() string { return locales.RoomRejoin(cx) }, func() {
					lr := item()
					a.rejoinLeftRoom(cx, lr.ID, lr.Name, lr.IsSpace, nil, nil)
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string {
			if item().IsSpace {
				return locales.SpaceForget(cx)
			}
			return locales.RoomForget(cx)
		}, func() {
			if rid := item().ID; rid != "" {
				a.forgetRoomTarget.Set(rid)
			}
		}),
	)
}

// leftRoomBanner replaces the composer when viewing an archived left room.
func (a *App) leftRoomBanner(cx *core.Scope) core.Node {
	rejoining := core.NewSignal(cx, false)

	currentLeft := func() (state.LeftRoom, bool) {
		_ = a.rev.Get()
		return a.leftRoomCopy(a.selectedRoom.Get())
	}

	return core.View{
		TestID: "left-room-banner",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				Wrap:           core.Wrap,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            uiPt(12),
				Padding:        edgesXY(uiPt(16), uiPt(12)),
				Background:     p.Fill,
				Borders:        core.Edges{Top: 1},
				BorderColor:    p.Hairline,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(uiPt(180)),
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(10),
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						lr, _ := currentLeft()
						return core.Icon{
							SVG: a.leftBannerIcon(lr),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
							},
						}
					}),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: uiPt(2)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									lr, ok := currentLeft()
									if !ok {
										return ""
									}
									return a.leftBannerHeading(cx, lr)
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
								},
							},
							core.Show{
								When: func() bool {
									lr, ok := currentLeft()
									return ok && strings.TrimSpace(lr.Reason) != ""
								},
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string {
											lr, _ := currentLeft()
											return locales.LeftBannerReason(cx, strings.TrimSpace(lr.Reason))
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
										},
									}
								},
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool {
							lr, ok := currentLeft()
							return ok && lr.Membership != event.MembershipBan
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwCompactButtonBusy(cx, func() string { return locales.RoomRejoin(cx) }, adwButtonRegular, nil, rejoining.Get, func() {
								lr, ok := currentLeft()
								if ok {
									a.rejoinLeftRoom(cx, lr.ID, lr.Name, lr.IsSpace, rejoining, nil)
								}
							})
						},
					},
					a.adwCompactButton(cx, func() string { return locales.RoomForget(cx) }, adwButtonDestructive, func() {
						if rid := a.selectedRoom.Get(); rid != "" {
							a.forgetRoomTarget.Set(rid)
						}
					}),
				},
			},
		},
	}
}
