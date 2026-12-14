// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) backgroundAccountsUnread() (highlights, notifs int) {
	for _, sum := range a.accountSummaries() {
		if sum.Active {
			continue
		}
		highlights += sum.UnreadHighlights + sum.InviteCount
		notifs += sum.UnreadNotifs
	}
	return highlights, notifs
}

// userAccountChip renders the userBar identity chip as the trigger for the
// account switcher popover. Left-clicking always opens the switcher; right-click
// is handled by the surrounding context menu in userBar.
func (a *App) userAccountChip(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	confirmLogout := core.NewSignal(cx, false)
	closePopover := func() {
		confirmLogout.Set(false)
		open.Set(false)
	}

	displayName := func() string {
		_ = a.rev.Get()
		var s string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { s = st.Account.DisplayName })
		}
		if s == "" {
			return locales.CommonUser(cx)
		}
		return s
	}
	avatarMXC := func() id.ContentURIString {
		_ = a.rev.Get()
		var u id.ContentURIString
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { u = st.Account.AvatarMXC })
		}
		return u
	}
	userID := func() string {
		_ = a.rev.Get()
		var s string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { s = string(st.Account.UserID) })
		}
		return s
	}

	trigger := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        10,
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pt(34),
					Height:     core.Pt(34),
					Position:   core.Relative,
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						avatarMXC,
						func() string { return state.AbbrFor(displayName()) },
						func() int { return state.ColorIndexFor(userID()) },
						34, 999, 13.5,
					),
					core.Show{
						When: a.loggingOut.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "sidebar-logging-out",
								StyleFunc: func() core.Style {
									return core.Style{
										Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(34), Height: core.Pt(34),
										CornerRadius: 999, Background: a.palette().RailBG.Faded(0.7),
										AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{nsui.Spinner{Size: 18, LineWidth: 2, Tint: func() core.Color { return a.palette().Text }}},
							}
						},
					},
					// Presence dot at bottom-right when known.
					core.Show{
						When: func() bool { return a.userPresence(id.UserID(userID())) != state.PresenceUnknown },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-1),
										Bottom:       core.Pt(-1),
										Width:        core.Pt(10),
										Height:       core.Pt(10),
										CornerRadius: 999,
										Background:   presenceColor(p, a.userPresence(id.UserID(userID()))),
										BorderWidth:  2,
										BorderColor:  p.RailBG,
									}
								},
							}
						},
					},
					// Unread dot at top-right when a background account has mentions, invites, or notifications.
					core.Show{
						When: func() bool {
							hl, notif := a.backgroundAccountsUnread()
							return hl > 0 || notif > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "account-switcher-unread-dot",
								StyleFunc: func() core.Style {
									p := a.palette()
									hl, _ := a.backgroundAccountsUnread()
									dotColor := p.Blue
									if hl > 0 {
										dotColor = p.Red
									}
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-2),
										Top:          core.Pt(-2),
										Width:        core.Pt(10),
										Height:       core.Pt(10),
										CornerRadius: 999,
										Background:   dotColor,
										BorderWidth:  2,
										BorderColor:  p.RailBG,
									}
								},
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Text{
						ContentFunc: displayName,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: userID,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize: 11.5,
								Color:    a.palette().Overlay1,
							}
						},
					},
				},
			},
			core.Icon{
				SVG: lucide.ChevronsUpDown(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   14,
						Color:      a.palette().Overlay1,
						FlexShrink: core.NoShrink,
					}
				},
			},
		},
	}

	return base.Popover{
		Open: open.Get,
		OnOpenChange: func(v bool, _ base.Reason) {
			if !v {
				confirmLogout.Set(false)
			}
			open.Set(v)
		},
		Placement:     core.PlaceTop,
		Align:         core.AlignStart,
		Offset:        8,
		Margin:        8,
		LabelFunc:     func() string { return locales.AccountSwitch(cx) },
		TestID:        "account-switcher-trigger",
		Tooltip:       a.tooltipFunc(func() string { return locales.AccountSwitch(cx) }),
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: 6}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if open.Get() {
				bg = p.ActiveBG
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Padding:      core.Edges{Left: 4, Top: 4, Right: 6, Bottom: 4},
				CornerRadius: 8,
				FlexGrow:     1,
				MinWidth:     core.Pt(0),
				Background:   bg,
				Hover:        &core.Style{Background: p.HoverBG},
			}
		},
		PopupStyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:        core.Pt(292),
				MaxWidth:     core.Pct(92),
				Padding:      core.All(6),
				CornerRadius: 12,
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Trigger: trigger,
		Children: []core.Node{
			core.Show{
				When: open.Get,
				Then: func(popCx *core.Scope) core.Node {
					return a.accountSwitcherContent(popCx, confirmLogout, closePopover)
				},
			},
		},
	}
}

func (a *App) accountSwitcherContent(cx *core.Scope, confirmLogout *core.Signal[bool], closePopover func()) core.Node {
	itemsFn := func() []matrix.AccountSummary {
		if a.accounts != nil {
			return a.accountSummaries()
		}
		_ = a.rev.Get()
		var acc state.AccountState
		var pres state.PresenceState
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) {
				acc = st.Account
				pres = st.Presence[acc.UserID]
			})
		}
		return []matrix.AccountSummary{{
			ID:            "local",
			UserID:        acc.UserID,
			HomeserverURL: acc.HomeserverURL,
			DisplayName:   acc.DisplayName,
			AvatarMXC:     acc.AvatarMXC,
			LoggedIn:      acc.LoggedIn,
			Verified:      acc.Verified,
			SyncStatus:    acc.SyncStatus,
			Presence:      pres,
			Active:        true,
		}}
	}

	divider := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Height:     core.Pt(1),
					Background: a.palette().Hairline,
					Margin:     edgesXY(6, 4),
				}
			},
		}
	}

	actionRow := func(testID string, icon func() *core.SVG, label func() string, destructive bool, onPress func()) core.Node {
		return core.View{
			TestID:    testID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Height:       core.Pt(34),
					Padding:      edgesXY(10, 0),
					CornerRadius: 8,
					Hover:        &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext1
						if destructive {
							c = p.Red
						}
						return core.Style{FontSize: 15, Color: c, FlexShrink: core.NoShrink}
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Text
						if destructive {
							c = p.Red
						}
						return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: c}
					},
				},
			},
		}
	}

	var footer []core.Node
	if a.accounts != nil {
		footer = append(footer, actionRow(
			"account-switcher-add",
			lucide.UserPlus,
			func() string { return locales.AccountSwitcherAdd(cx) },
			false,
			func() {
				closePopover()
				a.startAddAccount(cx)
			},
		))
	}
	footer = append(footer,
		actionRow(
			"account-switcher-profile",
			lucide.User,
			func() string { return locales.SidebarEditProfile(cx) },
			false,
			func() {
				closePopover()
				a.openSettingsTab("profile")
			},
		),
		divider(),
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						actionRow(
							"account-switcher-logout",
							lucide.LogOut,
							func() string {
								if confirmLogout.Get() {
									return locales.SettingsConfirmLogOut(cx)
								}
								return locales.CommonLogOut(cx)
							},
							true,
							func() {
								if !confirmLogout.Get() {
									confirmLogout.Set(true)
									return
								}
								closePopover()
								a.logOut(cx, nil)
							},
						),
					},
				},
				core.Show{
					When: confirmLogout.Get,
					Then: func(cx *core.Scope) core.Node {
						return withTestID(
							a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsCancelLogOut(cx) }, nil, func() {
								confirmLogout.Set(false)
							}),
							"account-switcher-logout-cancel",
						)
					},
				},
			},
		},
	)

	children := []core.Node{
		core.Scroll{
			Style: core.Style{MaxHeight: core.Pt(300)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Column, Gap: 2},
					Children: []core.Node{
						core.Each(itemsFn, func(s matrix.AccountSummary) string { return s.ID }, func(rowCx *core.Scope, item func() matrix.AccountSummary, _ func() int) core.Node {
							return a.accountSwitcherRow(rowCx, item, closePopover)
						}),
					},
				},
			},
		},
		divider(),
	}
	children = append(children, footer...)

	return core.View{
		TestID:   "account-switcher-popover",
		Style:    core.Style{Direction: core.Column, Gap: 2},
		Children: children,
	}
}

func (a *App) accountSwitcherRow(cx *core.Scope, item func() matrix.AccountSummary, closePopover func()) core.Node {
	idKey := core.Untracked(cx, func() string { return item().ID })
	var svc *matrix.Service
	if a.accounts != nil {
		if sess := a.accounts.Session(idKey); sess != nil {
			svc = sess.Service
		}
	}

	displayName := func() string {
		s := item()
		if s.DisplayName != "" {
			return s.DisplayName
		}
		if s.UserID != "" {
			return string(s.UserID)
		}
		return locales.CommonUser(cx)
	}

	return core.View{
		TestID:    "account-switcher-row-" + idKey,
		LabelFunc: displayName,
		OnPress: func(core.PressEvent) {
			s := item()
			closePopover()
			if !s.Active && a.accounts != nil {
				a.switchAccount(s.ID)
			}
		},
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if item().Active {
				bg = p.ActiveBG
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      edgesXY(8, 7),
				CornerRadius: 8,
				Background:   bg,
				Hover:        &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pt(32),
					Height:     core.Pt(32),
					Position:   core.Relative,
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					a.adwAvatarForService(
						cx,
						svc,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return state.AbbrFor(displayName()) },
						func() int { return state.ColorIndexFor(string(item().UserID)) },
						32, 999, 12.5,
					),
					core.Show{
						When: func() bool { return item().Presence != state.PresenceUnknown },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-1),
										Bottom:       core.Pt(-1),
										Width:        core.Pt(9),
										Height:       core.Pt(9),
										CornerRadius: 999,
										Background:   presenceColor(p, item().Presence),
										BorderWidth:  2,
										BorderColor:  p.PopoverBG,
									}
								},
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
				Children: []core.Node{
					core.Text{
						ContentFunc: displayName,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: func() string { return string(item().UserID) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize: 11.5,
								Color:    a.palette().Subtext0,
							}
						},
					},
				},
			},
			// Trailing unread indicator or active check mark.
			core.Show{
				When: func() bool { return item().Active },
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: a.palette().Text, FlexShrink: core.NoShrink}
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							s := item()
							return s.UnreadHighlights+s.InviteCount > 0 || s.UnreadNotifs > 0 || s.UnreadMessages > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool {
									s := item()
									return s.UnreadHighlights+s.InviteCount > 0 || s.UnreadNotifs > 0
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											p := a.palette()
											s := item()
											bg := p.Blue
											if s.UnreadHighlights+s.InviteCount > 0 {
												bg = p.Red
											}
											return core.Style{
												MinWidth:       core.Pt(18),
												Height:         core.Pt(18),
												Padding:        edgesXY(5, 0),
												CornerRadius:   9,
												Background:     bg,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												FlexShrink:     core.NoShrink,
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													s := item()
													n := s.UnreadHighlights + s.InviteCount
													if n == 0 {
														n = s.UnreadNotifs
													}
													if n > 99 {
														return "99+"
													}
													return strconv.Itoa(n)
												},
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   11,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().AccentFG,
													}
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											return core.Style{
												Width:        core.Pt(7),
												Height:       core.Pt(7),
												CornerRadius: 999,
												Background:   a.palette().Overlay1,
												FlexShrink:   core.NoShrink,
											}
										},
									}
								},
							}
						},
					}
				},
			},
		},
	}
}
