// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/theme"
)

func (a *App) logoutAll(ctx context.Context, svc *matrix.Service) error {
	if a.logoutAllFn != nil {
		return a.logoutAllFn(ctx)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.LogoutAll(ctx)
}

// logoutAllGroup is the Account tab's row that opens the dialog that signs
// every session out, for accounts Crychic manages. Servers with an account
// page list sessions there instead.
func (a *App) logoutAllGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.accountVia().clientServer() },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, nil, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.AccountLogoutAll(cx) },
					func() string { return locales.AccountLogoutAllDesc(cx) },
					a.adwChevronIcon(), a.openLogoutAllDialog), "account-logout-all"))
		},
	}
}

// openLogoutAllDialog signs every session of the account out, this device
// included, after the user confirms.
func (a *App) openLogoutAllDialog() {
	presentPopup(a, "logout-all", struct{}{}, func(cx *core.Scope, _ func() struct{}, dismiss func()) adwPopupSpec {
		busy := core.NewSignal(cx, false)
		errText := core.NewSignal(cx, "")

		closeDialog := func() {
			if busy.Get() {
				return
			}
			dismiss()
		}

		confirm := func() {
			if busy.Get() {
				return
			}
			busy.Set(true)
			errText.Set("")
			svc := a.matrix
			go func() {
				err := a.logoutAll(context.Background(), svc)
				cx.Post(func() {
					busy.Set(false)
					if err != nil {
						errText.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					dismiss()
					a.settingsOpen.Set(false)
					a.showToast(locales.CommonLoggedOut(cx))
				})
			}()
		}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string { return locales.AccountLogoutAllTitle(cx) },
			Width:     uiPt(400),
			Body: []core.Node{
				core.View{
					Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.AccountLogoutAllWarning(cx) },
							Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
						},
						core.Show{
							When: func() bool {
								isGuest, _ := a.accountEncryptionRecoveryState()
								return !isGuest
							},
							Then: func(cx *core.Scope) core.Node {
								return a.adwDialogNotice(
									"account-logout-all-encryption-warning",
									lucide.TriangleAlert,
									func() bool {
										_, hasRecovery := a.accountEncryptionRecoveryState()
										return !hasRecovery
									},
									func() string {
										_, hasRecovery := a.accountEncryptionRecoveryState()
										if !hasRecovery {
											return locales.AccountLogoutAllNoRecoveryWarning(cx)
										}
										return locales.AccountLogoutAllNeedRecoveryWarning(cx)
									},
								)
							},
						},
						a.inlineError(errText),
					},
				},
			},
			Footer: []core.Node{
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				withTestID(a.adwCompactButtonBusy(cx, func() string { return locales.AccountLogoutAllConfirm(cx) },
					adwButtonDestructive, nil, busy.Get, confirm), "account-logout-all-confirm"),
			},
		}
	})
}
