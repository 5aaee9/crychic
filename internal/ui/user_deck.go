// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/connstate"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type userDeckMode string

const (
	userDeckClosed    userDeckMode = ""
	userDeckAccount   userDeckMode = "account"
	userDeckConn      userDeckMode = "conn"
	userDeckTransfers userDeckMode = "transfers"
)

const (
	userDeckHeight         = 380
	userDeckSwipeThreshold = 24
	userDeckSwipeVelocity  = 300
)

func (a *App) usesUserDeck() bool { return a.isMobileLayout() }

func (a *App) initUserDeck(cx *core.Scope) {
	a.userDeck = core.NewSignal(cx, userDeckClosed)
	cx.Effect(func() {
		mobile := a.usesUserDeck()
		pane := a.activePane.Get()
		if !mobile || pane != paneRooms {
			cx.Untrack(func() {
				if a.userDeck.GetUntracked() != userDeckClosed {
					a.userDeck.Set(userDeckClosed)
				}
			})
		}
	})
}

func (a *App) userDeckMode() userDeckMode {
	if a.userDeck == nil {
		return userDeckClosed
	}
	return a.userDeck.Get()
}

func (a *App) toggleUserDeck(mode userDeckMode) {
	if a.userDeck == nil {
		return
	}
	if a.userDeck.GetUntracked() == mode {
		a.userDeck.Set(userDeckClosed)
		return
	}
	a.userDeck.Set(mode)
}

func (a *App) closeUserDeck() bool {
	if a.userDeck == nil || a.userDeck.GetUntracked() == userDeckClosed {
		return false
	}
	a.userDeck.Set(userDeckClosed)
	return true
}

func (a *App) isUserDeckOpen() bool {
	return a.usesUserDeck() && a.userDeckMode() != userDeckClosed
}

// accountHubContent renders the unified account hub shared by the desktop
// account popover and the mobile bottom control deck.
func (a *App) accountHubContent(cx *core.Scope, closeHub func(), inDeck bool) core.Node {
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
				}
			},
		}
	}

	quickTile := func(testID string, icon func() *core.SVG, label func() string, tooltip func() string, onPress func()) core.Node {
		return core.View{
			TestID:    testID,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(tooltip),
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					FlexGrow:       1,
					FlexBasis:      core.Pt(0),
					MinWidth:       core.Pt(0),
					Direction:      core.Column,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(4),
					Padding:        edgesXY(uiPt(6), uiPt(9)),
					CornerRadius:   uiPt(10),
					Background:     p.Hover,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Active},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), Color: a.roles().Text, FlexShrink: core.NoShrink}
					},
				},
				core.Text{
					ContentFunc:   label,
					MaxLines:      1,
					EllipsizeMode: core.EllipsizeTail,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
					},
				},
			},
		}
	}

	quickStrip := core.View{
		TestID: "user-hub-quick-actions",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignStretch,
			Gap:        uiPt(8),
			Padding:    edgesXY(uiPt(12), uiPt(12)),
		},
		Children: []core.Node{
			quickTile(
				"user-hub-qr",
				lucide.QrCode,
				func() string { return locales.UserDeckQR(cx) },
				func() string { return locales.ShareQRShow(cx) },
				func() {
					closeHub()
					a.showShareQR(a.ownShareQR())
				},
			),
			core.Show{
				When: cx.Env().CanScanCode,
				Then: func(tileCx *core.Scope) core.Node {
					return quickTile(
						"user-hub-scan",
						lucide.ScanQrCode,
						func() string { return locales.UserDeckScan(tileCx) },
						func() string { return locales.ScanQRCode(tileCx) },
						func() {
							closeHub()
							a.scanQR(cx)
						},
					)
				},
			},
			core.Show{
				When: func() bool { return a.nfcSupported(cx) },
				Then: func(tileCx *core.Scope) core.Node {
					return quickTile(
						"user-hub-nfc",
						lucide.Nfc,
						func() string { return locales.UserDeckNFC(tileCx) },
						func() string { return locales.NfcTapMenu(tileCx) },
						func() {
							closeHub()
							a.openNFCTap()
						},
					)
				},
			},
			quickTile(
				"user-hub-theme",
				lucide.SunMoon,
				func() string { return locales.UserDeckTheme(cx) },
				func() string { return locales.ThemeSwitchMenu(cx) },
				func() {
					a.toggleTheme(cx)
				},
			),
		},
	}

	actionRow := func(testID string, icon func() *core.SVG, label func() string, destructive bool, chevron bool, onPress func()) core.Node {
		children := []core.Node{
			core.Icon{
				SVG: icon(),
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if destructive {
						c = p.Danger
					}
					return core.Style{FontSize: uiPt(16), Color: c, FlexShrink: core.NoShrink}
				},
			},
			core.Text{
				ContentFunc:   label,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.Text
					if destructive {
						c = p.Danger
					}
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: c}
				},
			},
		}
		if chevron {
			children = append(children, core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
				},
			})
		}
		return core.View{
			TestID:    testID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(12),
					Height:     core.Pt(uiPt(42)),
					Padding:    edgesXY(uiPt(16), 0),
					Cursor:     core.CursorPointer,
					Hover:      &core.Style{Background: p.Hover},
				}
			},
			Children: children,
		}
	}

	addAccountRow := core.Show{
		When: func() bool { return a.accounts != nil },
		Then: func(addCx *core.Scope) core.Node {
			return core.View{
				TestID:    "account-switcher-add",
				LabelFunc: func() string { return locales.AccountSwitcherAdd(addCx) },
				OnPress: func(core.PressEvent) {
					closeHub()
					a.startAddAccount(cx)
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          uiPt(10),
						Padding:      edgesXY(uiPt(8), uiPt(7)),
						CornerRadius: uiPt(8),
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.Hover},
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								CornerRadius:   uiPt(999),
								Background:     a.roles().Hover,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								FlexShrink:     core.NoShrink,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.UserPlus(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
								},
							},
						},
					},
					core.Text{
						ContentFunc:   func() string { return locales.AccountSwitcherAdd(addCx) },
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text, MinWidth: core.Pt(0)}
						},
					},
				},
			}
		},
	}

	multiAccount := func() bool { return len(itemsFn()) > 1 }
	surfaceColor := func() core.Color {
		if inDeck {
			return a.roles().Rail
		}
		return a.roles().Popover
	}

	accountsSection := core.View{
		Style: core.Style{Direction: core.Column, Gap: uiPt(2), Padding: edgesXY(uiPt(8), uiPt(6))},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(uiPt(196))},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Column, Gap: uiPt(2)},
						Children: []core.Node{
							core.Each(itemsFn, accountRowKey, func(rowCx *core.Scope, item func() matrix.AccountSummary, _ func() int) core.Node {
								return a.accountSwitcherRow(rowCx, item, closeHub, multiAccount, surfaceColor)
							}),
						},
					},
				},
			},
			addAccountRow,
		},
	}

	return core.View{
		TestID: "account-switcher-popover",
		Style:  core.Style{Direction: core.Column},
		Children: []core.Node{
			quickStrip,
			divider(),
			accountsSection,
			divider(),
			core.Show{
				When: a.isGuestAccount,
				Then: func(uCx *core.Scope) core.Node {
					return actionRow(
						"account-switcher-upgrade",
						lucide.UserCheck,
						func() string { return locales.GuestUpgradeAction(uCx) },
						false, true,
						func() {
							closeHub()
							a.guestUpgradeOpen.Set(true)
						},
					)
				},
				Else: func(uCx *core.Scope) core.Node {
					return actionRow(
						"account-switcher-profile",
						lucide.User,
						func() string { return locales.SidebarEditProfile(uCx) },
						false, true,
						func() {
							closeHub()
							a.openSettingsTab("profile")
						},
					)
				},
			},
			actionRow(
				"account-switcher-devices",
				lucide.Shield,
				func() string { return locales.SidebarDevicesSecurity(cx) },
				false, true,
				func() {
					closeHub()
					a.openSettingsTab("devices")
				},
			),
			divider(),
			actionRow(
				"account-switcher-logout",
				lucide.LogOut,
				func() string { return locales.CommonLogOut(cx) },
				true, false,
				func() {
					closeHub()
					a.logoutOpen.Set(true)
				},
			),
		},
	}
}

// userDeckScrim dims the room list above an open mobile bottom deck and
// dismisses the deck on tap.
func (a *App) userDeckScrim(cx *core.Scope) core.Node {
	return core.View{
		TestID: "user-deck-scrim",
		OnPress: func(core.PressEvent) {
			a.closeUserDeck()
		},
		StyleFunc: func() core.Style {
			open := a.isUserDeckOpen()
			op := core.Alpha(0)
			pe := core.PointerEventsNone
			if open {
				op = core.Alpha(1)
				pe = core.PointerEventsAuto
			}
			return core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(0),
				Left:          core.Pt(0),
				Right:         core.Pt(0),
				Bottom:        core.Pt(0),
				ZIndex:        20,
				Background:    a.roles().Shadow,
				Opacity:       op,
				PointerEvents: pe,
				Transition: core.Transition{
					Duration:   motionNormal,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity,
				},
			}
		},
	}
}

// userDeckPanel is the mobile-mode bottom deck that expands underneath userBar,
// pushing userBar and the room list upward smoothly.
func (a *App) userDeckPanel(cx *core.Scope) core.Node {
	activeMode := func() userDeckMode {
		if !a.usesUserDeck() {
			return userDeckClosed
		}
		return a.userDeckMode()
	}
	initUses := core.Untracked(cx, a.usesUserDeck)
	initMode := core.Untracked(cx, activeMode)
	shownMode := core.NewSignal(cx, initMode)
	prevUses := initUses
	prevOpen := initMode != userDeckClosed
	var stopClose func() bool
	cancelClose := func() {
		if stopClose != nil {
			stopClose()
			stopClose = nil
		}
	}
	cx.Cleanup(cancelClose)
	cx.Effect(func() {
		uses := a.usesUserDeck()
		next := activeMode()
		cx.Untrack(func() {
			if !uses {
				cancelClose()
				shownMode.Set(userDeckClosed)
				prevUses = false
				prevOpen = false
				return
			}
			open := next != userDeckClosed
			if open {
				cancelClose()
				shownMode.Set(next)
				if prevUses && !prevOpen && !cx.Env().ReduceMotion() {
					cx.AnimateLayout(motionPaneLayoutAnim())
				}
			} else {
				cancelClose()
				if prevUses && prevOpen && !cx.Env().ReduceMotion() {
					cx.AnimateLayout(motionPaneLayoutAnim())
					stopClose = cx.AfterFunc(motionPane, func() {
						stopClose = nil
						if !a.isUserDeckOpen() {
							shownMode.Set(userDeckClosed)
						}
					})
				} else {
					shownMode.Set(userDeckClosed)
				}
			}
			prevUses = uses
			prevOpen = open
		})
	})
	deckHeight := func() core.Points {
		if activeMode() == userDeckClosed {
			return 0
		}
		return uiPt(userDeckHeight) + core.Insets(cx).Bottom
	}

	return core.View{
		TestID: "user-deck-panel",
		StyleFunc: func() core.Style {
			p := a.roles()
			h := deckHeight()
			op := core.Alpha(0)
			pe := core.PointerEventsNone
			borderTop := core.Points(0)
			var padEnv core.EnvEdges
			if h > 0 {
				op = core.Alpha(1)
				pe = core.PointerEventsAuto
				borderTop = 1
				padEnv = core.EnvEdges{Left: core.EnvSafeArea, Right: a.leftPaneRight(), Bottom: core.EnvSafeArea}
			}
			return core.Style{
				Height:        core.Pt(h),
				FlexShrink:    core.NoShrink,
				Overflow:      core.Hidden,
				Background:    p.Rail,
				Borders:       core.Edges{Top: borderTop},
				BorderColor:   p.Hairline,
				PaddingEnv:    padEnv,
				Opacity:       op,
				PointerEvents: pe,
				Transition: core.Transition{
					Duration:   motionPane,
					Easing:     snappyCurve,
					Properties: core.TransitionLayout | core.TransitionOpacity,
				},
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return shownMode.Get() == userDeckAccount },
				Then: func(deckCx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							a.accountHubContent(deckCx, func() { a.closeUserDeck() }, true),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return shownMode.Get() == userDeckConn },
				Then: func(deckCx *core.Scope) core.Node {
					return a.userDeckConnBody(deckCx)
				},
			},
			core.Show{
				When: func() bool { return shownMode.Get() == userDeckTransfers },
				Then: func(deckCx *core.Scope) core.Node {
					return a.userDeckTransfersBody(deckCx)
				},
			},
		},
	}
}

func (a *App) userDeckConnBody(cx *core.Scope) core.Node {
	openSig := core.NewSignal(cx, true)
	cx.Effect(func() {
		if !openSig.Get() {
			cx.Untrack(func() { a.closeUserDeck() })
		}
	})
	raw := core.NewMemo(cx, func() connstate.State {
		_ = a.rev.Get()
		c := a.conn()
		if c == nil {
			return connstate.Initializing
		}
		s, _ := c.ConnState()
		return s
	})
	conn := a.connShown(cx, raw.Get)
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			a.connPanel(cx, openSig, conn),
		},
	}
}

func (a *App) userDeckTransfersBody(cx *core.Scope) core.Node {
	hasFinished := func() bool {
		return slices.ContainsFunc(a.downloads.Items(), func(it downloadItem) bool { return it.Status.finished() })
	}
	return core.View{
		TestID: "user-deck-transfers",
		Style:  core.Style{Direction: core.Column, FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: uiPt(14), Top: uiPt(10), Right: uiPt(12), Bottom: uiPt(4)},
						FlexShrink:     core.NoShrink,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.DlTitle(cx) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightBold, Color: a.roles().Text}
						},
					},
					core.Show{
						When: hasFinished,
						Then: func(btnCx *core.Scope) core.Node {
							return a.adwCompactButton(btnCx, func() string { return locales.CommonClear(btnCx) }, adwButtonRegular, func() {
								a.clearFinishedDownloads()
							})
						},
					},
				},
			},
			a.downloadsListBody(cx),
		},
	}
}

func (a *App) copyMatrixID(cx *core.Scope, uid id.UserID) {
	if uid == "" {
		return
	}
	cx.SetClipboard(string(uid))
	a.showToast(locales.SidebarCopiedMatrixID(cx))
}
