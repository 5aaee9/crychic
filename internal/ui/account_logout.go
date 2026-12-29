// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

type logoutAccountInfo struct {
	userID    id.UserID
	name      string
	abbr      string
	avatarMXC id.ContentURIString
	colorIdx  int
}

func (a *App) currentLogoutAccount() logoutAccountInfo {
	var acc logoutAccountInfo
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			account := st.Account
			acc = logoutAccountInfo{
				userID:    account.UserID,
				name:      account.DisplayName,
				avatarMXC: account.AvatarMXC,
				colorIdx:  state.ColorIndexFor(string(account.UserID)),
			}
		})
	}
	if acc.name == "" {
		acc.name = string(acc.userID)
	}
	if acc.abbr == "" {
		acc.abbr = state.AbbrFor(acc.name)
	}
	return acc
}

// logoutAccountPill renders the inline account pill for the logout dialog.
// It is created directly rather than through adwUserPill so the inline
// attachment keeps the plain View layout that the surrounding sentence uses.
func (a *App) logoutAccountPill(cx *core.Scope) core.Node {
	leading := a.adwAvatar(
		cx,
		func() id.ContentURIString { return a.currentLogoutAccount().avatarMXC },
		func() string { return a.currentLogoutAccount().abbr },
		func() int { return a.currentLogoutAccount().colorIdx },
		uiPt(entityPillAvatarSize),
		uiPt(entityPillCapsuleRadius),
		uiPt(8),
	)
	return a.adwEntityPill(adwEntityPillOptions{
		TestID: "logout-account-pill",
		LabelFunc: func() string {
			return a.currentLogoutAccount().name
		},
		Tooltip: func() string {
			acc := a.currentLogoutAccount()
			if acc.name != "" && acc.userID != "" && acc.name != string(acc.userID) {
				return acc.name + "\n" + string(acc.userID)
			}
			return string(acc.userID)
		},
		OnPress: func() {
			if uid := a.currentLogoutAccount().userID; uid != "" {
				a.openUserDetails(cx, uid, "")
			}
		},
		TextFunc: func() string {
			return a.currentLogoutAccount().name
		},
		Leading: leading,
	})
}

func (a *App) accountEncryptionRecoveryState() (isGuest, hasRecovery bool) {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if a.store == nil {
		return false, false
	}
	a.store.WithRLock(func(st *state.Store) {
		isGuest = st.Account.IsGuest
		hasRecovery = st.Account.HasSSSS && st.Account.KeyBackup != state.KeyBackupOff
	})
	return isGuest, hasRecovery
}

func (a *App) isOnlyVerifiedDevice() bool {
	list := a.ownDevices.list.Get()
	if list == nil {
		return false
	}
	hasCurrent := false
	for _, dev := range *list {
		if dev.IsCurrent {
			hasCurrent = true
			continue
		}
		if dev.Verified {
			return false
		}
	}
	return hasCurrent
}

// adwDialogNotice renders a compact warning/danger notice card inside a confirmation dialog.
func (a *App) adwDialogNotice(testID string, icon func() *core.SVG, danger func() bool, text func() string) core.Node {
	return core.View{
		TestID: testID,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignStart,
				Gap:          uiPt(8),
				Padding:      edgesXY(uiPt(12), uiPt(10)),
				CornerRadius: uiPt(10),
				Background:   p.Card,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: icon(),
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.Warning
					if danger != nil && danger() {
						c = p.Danger
					}
					return core.Style{FontSize: uiPt(15), Color: c, FlexShrink: core.NoShrink, Margin: core.Edges{Top: uiPt(1.5)}}
				},
			},
			core.Text{
				ContentFunc: text,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FlexBasis:  core.Pt(0),
						MinWidth:   core.Pt(0),
						FontSize:   uiPt(12.5),
						LineHeight: uiPt(18),
						Color:      a.roles().TextSecondary,
					}
				},
			},
		},
	}
}

// logoutDialog confirms logging the active account out of this device.
func (a *App) logoutDialog(cx *core.Scope) core.Node {
	accountPill := a.logoutAccountPill(cx)
	closeDialog := func() {
		if a.loggingOut.Get() {
			return
		}
		a.logoutOpen.Set(false)
	}
	confirm := func() {
		if a.loggingOut.Get() {
			return
		}
		a.logOut(cx, func() {
			a.logoutOpen.Set(false)
			a.settingsOpen.Set(false)
		})
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.logoutOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.LogoutConfirmTitle(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							return spliceTemplateSpans(
								locales.LogoutConfirmDesc(cx, pillTokenA),
								pillSlot{Token: pillTokenA, Text: a.currentLogoutAccount().name, Pill: accountPill},
							)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().Text}
						},
					},
					core.Show{
						When: func() bool {
							isGuest, hasRecovery := a.accountEncryptionRecoveryState()
							if isGuest {
								return false
							}
							return !hasRecovery || a.isOnlyVerifiedDevice()
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwDialogNotice(
								"logout-encryption-warning",
								lucide.TriangleAlert,
								nil,
								func() string {
									_, hasRecovery := a.accountEncryptionRecoveryState()
									if !hasRecovery {
										return locales.LogoutEncryptionWarning(cx)
									}
									return locales.LogoutLastDeviceWarning(cx)
								},
							)
						},
					},
				},
			},
		},
		Footer: []core.Node{
			withTestID(
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				"logout-cancel",
			),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.CommonLogOut(cx) }, adwButtonDestructive, nil, a.loggingOut.Get, confirm),
				"logout-confirm",
			),
		},
	})
}
