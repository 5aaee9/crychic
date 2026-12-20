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

// accountSummaryUnread merges highlights, invites, and regular notifications
// into one total without double-counting highlights already included in
// UnreadNotifs.
func accountSummaryUnread(sum matrix.AccountSummary) (total int, highlight bool) {
	return max(sum.UnreadNotifs, sum.UnreadHighlights) + sum.InviteCount, sum.UnreadHighlights+sum.InviteCount > 0
}

func (a *App) backgroundAccountsUnread() (total int, highlight bool) {
	for _, sum := range a.accountSummaries() {
		if sum.Active {
			continue
		}
		n, hl := accountSummaryUnread(sum)
		total += n
		if hl {
			highlight = true
		}
	}
	return total, highlight
}

func (a *App) accountUnreadPill(testID string, counts func() (total int, highlight bool)) core.Node {
	return core.View{
		TestID: testID,
		StyleFunc: func() core.Style {
			p := a.roles()
			_, hl := counts()
			bg := p.Accent
			if hl {
				bg = p.Danger
			}
			return core.Style{
				MinWidth:       core.Pt(uiPt(18)),
				Height:         core.Pt(uiPt(18)),
				Padding:        edgesXY(uiPt(5), 0),
				CornerRadius:   uiPt(9),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					n, _ := counts()
					if n > 99 {
						return "99+"
					}
					return strconv.Itoa(n)
				},
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(11),
						FontWeight: core.FontWeightBold,
						Color:      a.roles().OnAccent,
					}
				},
			},
		},
	}
}

// userAccountChip renders the userBar identity chip as the trigger for the
// account switcher popover. Left-clicking always opens the switcher; right-click
// is handled by the surrounding context menu in userBar.
func (a *App) userAccountChip(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	closePopover := func() {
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
			Padding:    core.Edges{Left: uiPt(4), Top: uiPt(4), Right: uiPt(6), Bottom: uiPt(4)},
			Gap:        uiPt(10),
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pt(uiPt(34)),
					Height:     core.Pt(uiPt(34)),
					Position:   core.Relative,
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						avatarMXC,
						func() string { return state.AbbrFor(displayName()) },
						func() int { return state.ColorIndexFor(userID()) },
						uiPt(34), uiPt(999), uiPt(13.5),
					),
					core.Show{
						When: a.loggingOut.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "sidebar-logging-out",
								StyleFunc: func() core.Style {
									return core.Style{
										Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(uiPt(34)), Height: core.Pt(uiPt(34)),
										CornerRadius: uiPt(999), Background: a.roles().Rail.Faded(0.7),
										AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{nsui.Spinner{Size: uiPt(18), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Text }}},
							}
						},
					},
					// Presence dot at bottom-right when known.
					core.Show{
						When: func() bool { return a.userPresence(id.UserID(userID())) != state.PresenceUnknown },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-1),
										Bottom:       core.Pt(-1),
										Width:        core.Pt(uiPt(10)),
										Height:       core.Pt(uiPt(10)),
										CornerRadius: uiPt(999),
										Background:   presenceColor(p, a.userPresence(id.UserID(userID()))),
										BorderWidth:  uiPt(2),
										BorderColor:  p.Rail,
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
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								ContentFunc:   displayName,
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{
										MinWidth:   core.Pt(0),
										FlexShrink: core.Shrink(1),
										FontSize:   uiPt(13.5),
										FontWeight: core.FontWeightBold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Show{
								When: a.isGuestAccount,
								Then: func(cx *core.Scope) core.Node { return a.guestBadgePill(cx) },
							},
						},
					},
					core.Text{
						ContentFunc: userID,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize: uiPt(11.5),
								Color:    a.roles().TextSubtle,
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.Show{
						When: func() bool {
							if !a.showBackgroundAccountUnreadBadge() {
								return false
							}
							n, _ := a.backgroundAccountsUnread()
							return n > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return a.accountUnreadPill("account-switcher-unread-badge", a.backgroundAccountsUnread)
						},
					},
					core.Icon{
						SVG: lucide.ChevronsUpDown(),
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(14),
								Color:      a.roles().TextSubtle,
								FlexShrink: core.NoShrink,
							}
						},
					},
				},
			},
		},
	}

	return base.Popover{
		Open: open.Get,
		OnOpenChange: func(v bool, _ base.Reason) {
			open.Set(v)
		},
		Placement:     core.PlaceTop,
		Align:         core.AlignStart,
		Offset:        uiPt(8),
		Margin:        uiPt(8),
		LabelFunc:     func() string { return locales.AccountSwitch(cx) },
		TestID:        "account-switcher-trigger",
		Tooltip:       a.tooltipFunc(func() string { return locales.AccountSwitch(cx) }),
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(6)}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if open.Get() {
				bg = p.Active
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				CornerRadius: uiPt(8),
				FlexGrow:     1,
				MinWidth:     core.Pt(0),
				Background:   bg,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		PopupStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(292)),
				MaxWidth:     core.Pct(92),
				Padding:      core.All(uiPt(6)),
				CornerRadius: uiPt(12),
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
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
					return a.accountSwitcherContent(popCx, closePopover)
				},
			},
		},
	}
}

func (a *App) accountSwitcherContent(cx *core.Scope, closePopover func()) core.Node {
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
					Background: a.roles().Hairline,
					Margin:     edgesXY(uiPt(6), uiPt(4)),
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
				p := a.roles()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(10),
					Height:       core.Pt(uiPt(34)),
					Padding:      edgesXY(uiPt(10), 0),
					CornerRadius: uiPt(8),
					Hover:        &core.Style{Background: p.Hover},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextSecondary
						if destructive {
							c = p.Danger
						}
						return core.Style{FontSize: uiPt(15), Color: c, FlexShrink: core.NoShrink}
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.Text
						if destructive {
							c = p.Danger
						}
						return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: c}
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
		core.Show{
			When: a.isGuestAccount,
			Then: func(cx *core.Scope) core.Node {
				return actionRow(
					"account-switcher-upgrade",
					lucide.UserCheck,
					func() string { return locales.GuestUpgradeAction(cx) },
					false,
					func() {
						closePopover()
						a.guestUpgradeOpen.Set(true)
					},
				)
			},
			Else: func(cx *core.Scope) core.Node {
				return actionRow(
					"account-switcher-profile",
					lucide.User,
					func() string { return locales.SidebarEditProfile(cx) },
					false,
					func() {
						closePopover()
						a.openSettingsTab("profile")
					},
				)
			},
		},
		divider(),
		actionRow(
			"account-switcher-logout",
			lucide.LogOut,
			func() string { return locales.CommonLogOut(cx) },
			true,
			func() {
				closePopover()
				a.logoutOpen.Set(true)
			},
		),
	)

	children := []core.Node{
		core.Scroll{
			Style: core.Style{MaxHeight: core.Pt(uiPt(300))},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Column, Gap: uiPt(2)},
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
		Style:    core.Style{Direction: core.Column, Gap: uiPt(2)},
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
			p := a.roles()
			bg := core.Transparent
			if item().Active {
				bg = p.Active
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(8), uiPt(7)),
				CornerRadius: uiPt(8),
				Background:   bg,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pt(uiPt(32)),
					Height:     core.Pt(uiPt(32)),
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
						uiPt(32), uiPt(999), uiPt(12.5),
					),
					core.Show{
						When: func() bool { return item().Presence != state.PresenceUnknown },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-1),
										Bottom:       core.Pt(-1),
										Width:        core.Pt(uiPt(9)),
										Height:       core.Pt(uiPt(9)),
										CornerRadius: uiPt(999),
										Background:   presenceColor(p, item().Presence),
										BorderWidth:  uiPt(2),
										BorderColor:  p.Popover,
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
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								ContentFunc:   displayName,
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{
										MinWidth:   core.Pt(0),
										FlexShrink: core.Shrink(1),
										FontSize:   uiPt(13.5),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Show{
								When: func() bool { return item().IsGuest },
								Then: func(cx *core.Scope) core.Node { return a.guestBadgePill(cx) },
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return string(item().UserID) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize: uiPt(11.5),
								Color:    a.roles().TextMuted,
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
							return core.Style{FontSize: uiPt(15), Color: a.roles().Text, FlexShrink: core.NoShrink}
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
									n, _ := accountSummaryUnread(item())
									return n > 0
								},
								Then: func(cx *core.Scope) core.Node {
									return a.accountUnreadPill("", func() (int, bool) {
										return accountSummaryUnread(item())
									})
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											return core.Style{
												Width:        core.Pt(uiPt(7)),
												Height:       core.Pt(uiPt(7)),
												CornerRadius: uiPt(999),
												Background:   a.roles().TextSubtle,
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
