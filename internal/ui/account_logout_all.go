// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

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
	presentActionPopup(a, "logout-all", struct{}{}, func(ctl *actionPopupCtl[struct{}]) actionPopupSpec {
		cx := ctl.Cx
		return actionPopupSpec{
			Title: func() string { return locales.AccountLogoutAllTitle(cx) },
			Body: []core.Node{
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
			},
			ConfirmLabel:  func() string { return locales.AccountLogoutAllConfirm(cx) },
			ConfirmStyle:  adwButtonDestructive,
			ConfirmTestID: "account-logout-all-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				svc := a.matrix
				return func(ctx context.Context) error { return a.logoutAll(ctx, svc) }, func() {
					a.settingsOpen.Set(false)
					a.showToast(locales.CommonLoggedOut(cx))
				}
			},
		}
	})
}
