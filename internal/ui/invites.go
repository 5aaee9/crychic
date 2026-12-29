// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// inviteAction names the invite request in flight on the invite page.
type inviteAction uint8

const (
	inviteIdle inviteAction = iota
	inviteAccepting
	inviteDeclining
)

const (
	// Invite names come from untrusted stripped state, so the UI bounds them.
	inviteTitleMaxRunes   = 32
	inviteTitleBreakEvery = 8
)

// inviteTitle bounds an invite's room name for display in lists and headers.
func inviteTitle(name string) string {
	return truncateRunes(name, inviteTitleMaxRunes)
}

// inviteTitleWrapped bounds an invite's name and adds break opportunities
// inside long unbroken tokens so wrapping never overflows its container.
func inviteTitleWrapped(name string) string {
	s := inviteTitle(name)
	var b strings.Builder
	run := 0
	for _, r := range s {
		b.WriteRune(r)
		if unicode.IsSpace(r) {
			run = 0
			continue
		}
		run++
		if run == inviteTitleBreakEvery {
			b.WriteRune('\u200b')
			run = 0
		}
	}
	return strings.TrimSuffix(b.String(), "\u200b")
}

func (a *App) inviteAvatarMXC(inv state.Invite) id.ContentURIString {
	if !a.inviteAvatarsShown() {
		return ""
	}
	if inv.AvatarMXC != "" {
		return inv.AvatarMXC
	}
	if inv.IsDirect {
		return inv.InviterAvatarMXC
	}
	return ""
}

func (a *App) acceptInviteFunc() func(context.Context, id.RoomID) error {
	if a.acceptInviteFn != nil {
		return a.acceptInviteFn
	}
	if a.matrix != nil {
		return a.matrix.AcceptInvite
	}
	return nil
}

func (a *App) rejectInviteFunc() func(context.Context, id.RoomID) error {
	if a.rejectInviteFn != nil {
		return a.rejectInviteFn
	}
	if a.matrix != nil {
		return a.matrix.RejectInvite
	}
	return nil
}

func (a *App) rejectInviteAndBlockFunc() func(context.Context, id.RoomID) error {
	if a.rejectInviteAndBlockFn != nil {
		return a.rejectInviteAndBlockFn
	}
	if a.matrix != nil {
		return a.matrix.RejectInviteAndIgnoreInviter
	}
	return nil
}

// runInviteAction performs an invite request started outside the invite page.
// The invite row disappears on success; failures surface as a toast.
func (a *App) runInviteAction(roomID id.RoomID, do func(context.Context, id.RoomID) error, done func()) {
	if roomID == "" || do == nil {
		return
	}
	go func() {
		err := do(context.Background(), roomID)
		if err == nil && done == nil {
			return
		}
		a.postToRoot(func(cx *core.Scope) {
			if err != nil {
				a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
			}
			if done != nil {
				done()
			}
		})
	}()
}

// pendingRoomInvites lists the room invites shown in the current sidebar view.
func (a *App) pendingRoomInvites() []state.Invite {
	_ = a.rev.Get()
	if a.store == nil {
		return nil
	}
	return a.store.InvitesForSpace(a.selectedSpace.Get(), stateRoomFilter(a.roomFilter.Get()).Kind)
}

func (a *App) inviteSubtitle(cx *core.Scope, inv state.Invite) string {
	if inv.IsDirect {
		return locales.InviteDirectSubtitle(cx)
	}
	if inv.InviterName != "" {
		return locales.InviteInvitedBy(cx, inv.InviterName)
	}
	return locales.InviteRoomSubtitle(cx)
}

func (a *App) inviteStackItems(invites []state.Invite) []adwAvatarStackItem {
	start := max(len(invites)-3, 0)
	items := make([]adwAvatarStackItem, 0, len(invites)-start)
	for i := len(invites) - 1; i >= start; i-- {
		inv := invites[i]
		items = append(items, adwAvatarStackItem{
			Key:        string(inv.RoomID),
			AvatarMXC:  a.inviteAvatarMXC(inv),
			Abbr:       inv.Abbr,
			ColorIndex: inv.ColorIndex,
		})
	}
	return items
}

func (a *App) selectInvite(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	a.cancelOpenRoom()
	a.closeRoomNotification(roomID)
	a.selectedInvite.Set(roomID)
	if a.isSinglePane() {
		a.activePane.Set(paneChat)
	}
}

// inviteByID returns the pending invite for roomID, re-read on every store change.
func (a *App) inviteByID(roomID id.RoomID) (state.Invite, bool) {
	_ = a.rev.Get()
	var inv state.Invite
	var ok bool
	a.store.WithRLock(func(st *state.Store) {
		inv, ok = st.Invites[roomID]
	})
	return inv, ok
}

// mainPane shows the selected invite over the selected room.
func (a *App) mainPane(cx *core.Scope) core.Node {
	// Leave the invite page once the invite is resolved: an accepted invite
	// opens its room (or space) as soon as it arrives from sync, and a
	// declined or revoked one returns to the room shown before.
	cx.Effect(func() {
		rid := a.selectedInvite.Get()
		if rid == "" {
			return
		}
		if _, pending := a.inviteByID(rid); pending {
			return
		}
		cx.Untrack(func() {
			if a.blockInviteRoom.Get() == rid {
				a.blockInviteRoom.Set("")
			}
			var joined bool
			var isSpace bool
			a.store.WithRLock(func(st *state.Store) {
				if r, ok := st.Rooms[rid]; ok && r != nil {
					joined = true
					isSpace = r.IsSpace
				}
			})
			if joined {
				if isSpace {
					a.navigateSpace(rid)
					return
				}
				a.navigateRoom(rid)
				return
			}
			a.selectedInvite.Set("")
			if a.isSinglePane() {
				a.activePane.Set(paneRooms)
			}
		})
	})

	// The invite and thread pages cover the chat rather than replacing it, so
	// the chat keeps its state, scroll position, and layout underneath. The
	// covered pane is hidden while the invite is open so it does not take
	// pointer, keyboard, or accessibility focus.
	inviteOpen := func() bool { return a.selectedInvite.Get() != "" }
	return core.View{
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Column, Position: core.Relative},
		Children: []core.Node{
			a.guestUpgradeBanner(cx),
			core.View{
				InertFunc: inviteOpen,
				StyleFunc: func() core.Style {
					vis := core.VisibilityVisible
					if inviteOpen() {
						vis = core.VisibilityHidden
					}
					return core.Style{
						FlexGrow:   1,
						MinWidth:   core.Pt(0),
						Direction:  core.Column,
						Position:   core.Relative,
						Visibility: vis,
					}
				},
				Children: []core.Node{
					a.chatPane(cx),
					// The chat stays mounted under the blank pane so opening a
					// room does not rebuild it.
					core.Show{
						When: func() bool { return a.selectedRoom.Get() == "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Position:   core.Absolute,
										Left:       core.Pt(0),
										Top:        core.Pt(0),
										Right:      core.Pt(0),
										Bottom:     core.Pt(0),
										Background: a.roles().View,
									}
								},
								Children: []core.Node{
									core.Show{When: a.roomListLoading, Then: a.roomListSyncPage},
								},
							}
						},
					},
					core.Show{
						When: a.threadPageOpen,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Position:  core.Absolute,
									Left:      core.Pt(0),
									Top:       core.Pt(0),
									Right:     core.Pt(0),
									Bottom:    core.Pt(0),
									Direction: core.Column,
								},
								Children: []core.Node{a.threadPage(cx)},
							}
						},
					},
				},
			},
			core.Show{
				When: inviteOpen,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Position:  core.Absolute,
							Left:      core.Pt(0),
							Top:       core.Pt(0),
							Right:     core.Pt(0),
							Bottom:    core.Pt(0),
							Direction: core.Column,
						},
						Children: []core.Node{a.invitePane(cx)},
					}
				},
			},
		},
	}
}

func (a *App) inviteSidebarSection(cx *core.Scope) core.Node {
	invitesFn := a.pendingRoomInvites
	summary := core.NewMemoFunc(cx, func() []state.Invite {
		invites := invitesFn()
		if len(invites) <= 2 {
			return nil
		}
		return slices.Clone(invites)
	}, slices.Equal)
	return core.Show{
		When: func() bool { return len(invitesFn()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return len(invitesFn()) > 2 },
				Then: func(cx *core.Scope) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						invites := summary.Get()
						if len(invites) <= 2 {
							return nil
						}
						return a.inviteSummaryRow(cx, invites)
					})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: a.sidebarSectionStyle,
						Children: []core.Node{
							a.sectionHeader(cx, func() string { return locales.SidebarInvites(cx) }, a.inviteCollapsed.Get, a.inviteCollapsed.Set),
							core.Show{
								When: func() bool { return !a.inviteCollapsed.Get() },
								Then: func(cx *core.Scope) core.Node {
									return core.Each(invitesFn, func(inv state.Invite) id.RoomID { return inv.RoomID }, func(cx *core.Scope, item func() state.Invite, _ func() int) core.Node {
										return a.inviteRow(cx, item)
									})
								},
							},
						},
					}
				},
			}
		},
	}
}

// inviteSummaryRow condenses a long invite list into one line that opens the
// full invitation list dialog.
func (a *App) inviteSummaryRow(cx *core.Scope, invites []state.Invite) core.Node {
	count := func() string { return locales.InviteListCount(cx, len(invites)) }
	return core.View{
		TestID:    "invites-summary",
		LabelFunc: count,
		OnPress:   func(core.PressEvent) { a.inviteListOpen.Set(true) },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(10), uiPt(7)),
				CornerRadius: a.sidebarRowRadius(8),
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			a.adwAvatarStack(cx, a.inviteStackItems(invites), len(invites), 3, func() core.Color {
				return a.roles().Sidebar
			}),
			core.View{
				Style: core.Style{
					FlexGrow:       1,
					FlexShrink:     core.Shrink(1),
					MinWidth:       core.Pt(0),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
					Gap:            uiPt(4),
				},
				Children: []core.Node{
					core.Text{
						ContentFunc:   count,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								FontSize:   uiPt(13.5),
								FontWeight: core.FontWeightMedium,
								Color:      a.roles().TextSecondary,
							}
						},
					},
					core.Icon{
						SVG: lucide.ChevronRight(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					},
				},
			},
		},
	}
}

func (a *App) inviteRow(cx *core.Scope, item func() state.Invite) core.Node {
	isSelected := func() bool { return a.selectedInvite.Get() == item().RoomID }
	row := core.View{
		LabelFunc: func() string { return locales.InviteRowLabel(cx, inviteTitle(item().Name)) },
		OnPress:   func(core.PressEvent) { a.selectInvite(item().RoomID) },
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
				CornerRadius: a.sidebarRowRadius(9),
				Background:   bg,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return a.inviteAvatarMXC(item()) },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(40), uiPt(999), uiPt(15),
					),
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							a.policyRoomBadge(func() bool { return item().IsPolicy }),
							core.Text{
								ContentFunc: func() string { return inviteTitle(item().Name) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   uiPt(14.5),
										FontWeight: core.FontWeightBold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().ReceivedAt) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11), Color: a.roles().TextSubtle}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return a.inviteSubtitle(cx, item()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   uiPt(12.5),
										Color:      a.roles().TextSecondary,
									}
								},
							},
							core.View{
								TestID: "invite-open-pill",
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(uiPt(19)),
										Height:         core.Pt(uiPt(18)),
										CornerRadius:   uiPt(999),
										Background:     a.roles().Accent,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.ChevronRight(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(12),
												Color:      a.roles().OnAccent,
												FlexShrink: core.NoShrink,
											}
										},
									},
								},
							},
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
		a.adwContextMenuItemFunc(lucide.Check, func() string { return locales.InviteAccept(cx) }, func() {
			if rid := item().RoomID; rid != "" {
				a.runInviteAction(rid, a.acceptInviteFunc(), nil)
			}
		}),
		a.adwContextMenuItemFunc(lucide.X, func() string { return locales.InviteDecline(cx) }, func() {
			if rid := item().RoomID; rid != "" {
				a.runInviteAction(rid, a.rejectInviteFunc(), nil)
			}
		}),
		core.Show{
			When: func() bool { return item().Inviter != "" },
			Then: func(*core.Scope) core.Node { return a.adwContextMenuSeparator() },
		},
		core.Show{
			When: func() bool { return item().Inviter != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuDestructiveItemFunc(lucide.UserX, func() string { return locales.InviteDeclineAndIgnore(menuCx) }, func() {
					if rid := item().RoomID; rid != "" {
						a.blockInviteRoom.Set(rid)
					}
				})
			},
		},
	)
}

// inviteListDialog lists all pending invites for the sidebar view so many can
// be handled from one place.
func (a *App) inviteListDialog(cx *core.Scope) core.Node {
	pending := core.NewSignalFunc(cx, map[id.RoomID]bool{}, maps.Equal)
	closePopup := func() {
		if a.inviteListOpen != nil {
			a.inviteListOpen.Set(false)
		}
	}
	isPending := func(rid id.RoomID) bool { return pending.Get()[rid] }
	setPending := func(rid id.RoomID, on bool) {
		next := maps.Clone(pending.Get())
		if next == nil {
			next = map[id.RoomID]bool{}
		}
		if on {
			next[rid] = true
		} else {
			delete(next, rid)
		}
		pending.Set(next)
	}
	run := func(rid id.RoomID, do func(context.Context, id.RoomID) error) {
		if rid == "" || do == nil || isPending(rid) {
			return
		}
		setPending(rid, true)
		a.runInviteAction(rid, do, func() { setPending(rid, false) })
	}
	invitesFn := a.pendingRoomInvites
	cx.Effect(func() {
		if a.inviteListOpen.Get() && len(invitesFn()) == 0 {
			cx.Untrack(closePopup)
		}
	})

	row := func(rowCx *core.Scope, item func() state.Invite, _ func() int) core.Node {
		return core.View{
			TestID: "invite-dialog-row",
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(8),
					Padding:    edgesXY(uiPt(12), uiPt(8)),
					Background: p.Card,
				}
				if isPending(item().RoomID) {
					st.Opacity = core.Alpha(0.65)
				}
				return st
			},
			Children: []core.Node{
				core.View{
					Role:      core.RoleButton,
					LabelFunc: func() string { return locales.InviteRowLabel(rowCx, inviteTitle(item().Name)) },
					OnPress: func(core.PressEvent) {
						rid := item().RoomID
						closePopup()
						a.selectInvite(rid)
					},
					StyleFunc: func() core.Style {
						return core.Style{
							FlexGrow:     1,
							MinWidth:     core.Pt(0),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(10),
							Margin:       core.Edges{Left: uiPt(-6)},
							Padding:      edgesXY(uiPt(6), uiPt(4)),
							CornerRadius: uiPt(8),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: a.roles().Hover},
						}
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexShrink: core.NoShrink},
							Children: []core.Node{
								a.adwAvatar(
									rowCx,
									func() id.ContentURIString { return a.inviteAvatarMXC(item()) },
									func() string { return item().Abbr },
									func() int { return item().ColorIndex },
									uiPt(36), uiPt(999), uiPt(13),
								),
							},
						},
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
							Children: []core.Node{
								core.Text{
									ContentFunc:   func() string { return inviteTitle(item().Name) },
									MaxLines:      1,
									EllipsizeMode: core.EllipsizeTail,
									StyleFunc: func() core.Style {
										return core.Style{
											FlexShrink: core.Shrink(1),
											MinWidth:   core.Pt(0),
											FontSize:   uiPt(13.5),
											FontWeight: core.FontWeightSemibold,
											Color:      a.roles().Text,
										}
									},
								},
								core.Text{
									ContentFunc: func() string { return a.inviteSubtitle(rowCx, item()) },
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
									},
								},
							},
						},
					},
				},
				core.Show{
					When: func() bool { return isPending(item().RoomID) },
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }},
							},
						}
					},
					Else: func(actionsCx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2)},
							Children: []core.Node{
								a.adwIconButtonFunc(actionsCx, lucide.Check, func() string { return locales.InviteAccept(rowCx) }, nil, func() {
									run(item().RoomID, a.acceptInviteFunc())
								}),
								a.adwIconButtonFunc(actionsCx, lucide.X, func() string { return locales.InviteDecline(rowCx) }, nil, func() {
									run(item().RoomID, a.rejectInviteFunc())
								}),
								core.Show{
									When: func() bool { return item().Inviter != "" },
									Then: func(*core.Scope) core.Node {
										return a.adwIconButtonFunc(actionsCx, lucide.UserX, func() string { return locales.InviteDeclineAndIgnore(rowCx) }, nil, func() {
											rid := item().RoomID
											if rid == "" {
												return
											}
											closePopup()
											a.blockInviteRoom.Set(rid)
										})
									},
								},
							},
						}
					},
				},
			},
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.inviteListOpen != nil && a.inviteListOpen.Get() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc:        func() string { return locales.InviteListTitle(cx) },
		Width:            uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				StyleFunc: func() core.Style {
					if a.isMobileLayout() {
						return core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}
					}
					return core.Style{MaxHeight: core.Pt(uiPt(440))}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(uiPt(12))},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Background:   p.Card,
										CornerRadius: uiPt(12),
										BorderWidth:  1,
										BorderColor:  p.Border,
										Overflow:     core.Hidden,
									}
								},
								Children: []core.Node{
									core.Each(invitesFn, func(inv state.Invite) id.RoomID { return inv.RoomID }, func(rowCx *core.Scope, item func() state.Invite, index func() int) core.Node {
										return core.View{
											StyleFunc: func() core.Style {
												st := core.Style{}
												if index() < len(invitesFn())-1 {
													st.Borders = core.Edges{Bottom: 1}
													st.BorderColor = a.roles().Hairline
												}
												return st
											},
											Children: []core.Node{row(rowCx, item, index)},
										}
									}),
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closePopup),
		},
	})
}

func (a *App) invitePane(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, inviteIdle)
	errText := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = a.selectedInvite.Get()
		cx.Untrack(func() {
			busy.Set(inviteIdle)
			errText.Set("")
		})
	})

	invite := func() state.Invite {
		inv, _ := a.inviteByID(a.selectedInvite.Get())
		return inv
	}

	run := func(action inviteAction, do func(context.Context, id.RoomID) error) {
		rid := a.selectedInvite.Get()
		if busy.Get() != inviteIdle || rid == "" || do == nil {
			return
		}
		busy.Set(action)
		errText.Set("")
		go func() {
			err := do(context.Background(), rid)
			cx.Post(func() {
				if a.selectedInvite.Get() != rid {
					return
				}
				// A resolved invite leaves this page through mainPane. Joining
				// stays busy until the joined room arrives from sync.
				if err != nil || action != inviteAccepting {
					busy.Set(inviteIdle)
				}
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
				}
			})
		}()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.roles().View,
			}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					padLeft := uiPt(core.Points(16))
					if a.isSinglePane() {
						padLeft = uiPt(headerBackInset)
					}
					return core.Style{
						Height:      core.Pt(uiPt(headerBarHeight)),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: padLeft, Right: uiPt(12)},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: a.roles().Hairline,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return a.isSinglePane() && !a.verticalBar.holdsBack() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.InviteBackToRooms(cx) }, nil, func() {
								a.activePane.Set(paneRooms)
							})
						},
					},
				},
			},
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(uiPt(36))},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(uiPt(420)), AlignItems: core.AlignCenter, Gap: uiPt(10)},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return a.inviteAvatarMXC(invite()) },
										func() string { return invite().Abbr },
										func() int { return invite().ColorIndex },
										uiPt(96), uiPt(999), uiPt(36),
									),
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Gap:            uiPt(6),
											Margin:         core.Edges{Top: uiPt(6)},
										},
										Children: []core.Node{
											core.Text{
												TestID:      "invite-title",
												ContentFunc: func() string { return inviteTitleWrapped(invite().Name) },
												MaxLines:    3,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.Shrink(1),
														MinWidth:   core.Pt(0),
														FontSize:   uiPt(20),
														FontWeight: core.FontWeightBold,
														Color:      a.roles().Text,
														TextAlign:  core.TextAlignCenter,
													}
												},
											},
											core.Show{
												When: func() bool { return invite().IsEncrypted },
												Then: func(*core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.Lock(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(14), Color: a.roles().Success, FlexShrink: core.NoShrink}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool {
											inv := invite()
											return inv.CanonicalAlias != "" && string(inv.CanonicalAlias) != inv.Name
										},
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return string(invite().CanonicalAlias) },
												MaxLines:    1,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(12.5), Color: a.roles().TextMuted}
												},
											}
										},
									},
									core.Show{
										When: func() bool { return invite().Topic != "" },
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return invite().Topic },
												MaxLines:    4,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextSecondary, TextAlign: core.TextAlignCenter}
												},
											}
										},
									},
									core.Show{
										When: func() bool { return invite().Inviter != "" },
										Then: func(cx *core.Scope) core.Node {
											return a.inviterLine(cx, invite)
										},
									},
									core.Show{
										When: func() bool { return invite().Reason != "" },
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return "“" + invite().Reason + "”" },
												MaxLines:    4,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13.5), FontStyle: core.FontStyleItalic, Color: a.roles().TextMuted, TextAlign: core.TextAlignCenter}
												},
											}
										},
									},
									core.View{
										Style: core.Style{MinHeight: core.Pt(uiPt(18)), Margin: core.Edges{Top: uiPt(4)}},
										Children: []core.Node{
											core.Text{
												ContentFunc: errText.Get,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12.5), Color: a.roles().Danger, TextAlign: core.TextAlignCenter}
												},
											},
										},
									},
									core.View{
										Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
										Children: []core.Node{
											a.adwPillButtonBusy(cx, func() string { return locales.InviteAccept(cx) }, adwButtonSuggested, func() bool { return busy.Get() == inviteAccepting }, func() {
												run(inviteAccepting, a.acceptInviteFunc())
											}),
											a.adwPillButtonBusy(cx, func() string { return locales.InviteDecline(cx) }, adwButtonFlat, func() bool { return busy.Get() == inviteDeclining }, func() {
												run(inviteDeclining, a.rejectInviteFunc())
											}),
											core.Show{
												When: func() bool { return invite().Inviter != "" },
												Then: func(cx *core.Scope) core.Node {
													return a.adwPillButton(cx, func() string { return locales.InviteDeclineAndIgnore(cx) }, adwButtonDestructive, func() {
														if busy.Get() == inviteIdle {
															a.blockInviteRoom.Set(a.selectedInvite.Get())
														}
													})
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

// inviterLine names who sent the invite. The Matrix ID sits beside the
// display name because the name comes from the inviter and can impersonate.
func (a *App) inviterLine(cx *core.Scope, invite func() state.Invite) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), Margin: core.Edges{Top: uiPt(8)}},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.InviteInvitedByLabel(cx) },
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
				},
			},
			a.adwUserPill(cx, adwUserPillOptions{
				UserID:       func() id.UserID { return invite().Inviter },
				RoomID:       func() id.RoomID { return invite().RoomID },
				FallbackName: func() string { return invite().InviterName },
				FallbackMXC: func() id.ContentURIString {
					if !a.inviteAvatarsShown() {
						return ""
					}
					return invite().InviterAvatarMXC
				},
				LabelFormat: func(name string) string { return locales.InviteInviterLabel(cx, name) },
			}),
			core.Show{
				When: func() bool {
					inv := invite()
					return inv.InviterName != string(inv.Inviter)
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return string(invite().Inviter) },
						MaxLines:    1,
						Selectable:  core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(12), Color: a.roles().TextSubtle}
						},
					}
				},
			},
		},
	}
}

func (a *App) blockInviterDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = a.blockInviteRoom.Get()
		cx.Untrack(func() {
			errText.Set("")
		})
	})

	inviter := func() (name string, uid id.UserID) {
		inv, _ := a.inviteByID(a.blockInviteRoom.Get())
		return inv.InviterName, inv.Inviter
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.blockInviteRoom.Set("")
		errText.Set("")
	}

	confirm := func() {
		rid := a.blockInviteRoom.Get()
		do := a.rejectInviteAndBlockFunc()
		if busy.Get() || rid == "" || do == nil {
			return
		}
		name, _ := inviter()
		busy.Set(true)
		errText.Set("")
		go func() {
			err := do(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.blockInviteRoom.Set("")
				a.showToast(locales.InviteIgnoredToast(cx, name))
			})
		}()
	}

	inviterPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       func() id.UserID { _, uid := inviter(); return uid },
		RoomID:       a.blockInviteRoom.Get,
		FallbackName: func() string { name, _ := inviter(); return name },
		FallbackMXC: func() id.ContentURIString {
			if !a.inviteAvatarsShown() {
				return ""
			}
			inv, _ := a.inviteByID(a.blockInviteRoom.Get())
			return inv.InviterAvatarMXC
		},
		TestID: "block-inviter-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.blockInviteRoom.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.InviteIgnoreTitle(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							name, uid := inviter()
							if uid == "" {
								return nil
							}
							msgs := locales.For(cx)
							return userWithIDSpans(msgs, msgs.InviteIgnoreBody, uid, name, inviterPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Text{
								ContentFunc: errText.Get,
								StyleFunc: func() core.Style {
									return core.Style{Color: a.roles().Danger, FontSize: uiPt(12.5)}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string { return locales.InviteDeclineAndIgnore(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}
