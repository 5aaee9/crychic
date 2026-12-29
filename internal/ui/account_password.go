// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

func (a *App) changePassword(ctx context.Context, svc *matrix.Service, newPassword string, logoutDevices bool, auth *uia.Auth) error {
	if a.changePasswordFn != nil {
		return a.changePasswordFn(ctx, newPassword, logoutDevices, auth)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.ChangePassword(ctx, newPassword, logoutDevices, auth)
}

// canChangePassword reports whether the Account tab offers the password
// dialog: the server must let Crychic manage the account and allow changes.
func (a *App) canChangePassword() bool {
	a.observeService()
	return a.accountVia().clientServer() && a.serverCapabilities().CanChangePassword
}

// passwordGroup is the Account tab's password row, which opens the dialog.
func (a *App) passwordGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: a.canChangePassword,
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.AccountGroupPassword(cx) }, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.AccountChangePassword(cx) }, nil,
					a.adwChevronIcon(), a.openChangePasswordDialog), "account-change-password"))
		},
	}
}

// openChangePasswordDialog presents the dialog to set a new password, asking
// for the current one or a browser step when the server wants it.
func (a *App) openChangePasswordDialog() {
	presentActionPopup(a, "change-password", struct{}{}, func(ctl *actionPopupCtl[struct{}]) actionPopupSpec {
		cx := ctl.Cx
		newPassword := core.NewSignal(cx, "")
		confirmPassword := core.NewSignal(cx, "")
		logoutDevices := core.NewSignal(cx, true)
		prompt := newUIAPrompt(cx)

		// Servers may keep the request from the first attempt for the whole
		// authentication session, so a changed request starts a new one.
		cx.Effect(func() {
			_, _, _ = newPassword.Get(), confirmPassword.Get(), logoutDevices.Get()
			cx.Untrack(prompt.reset)
		})

		return actionPopupSpec{
			Title: func() string { return locales.AccountChangePassword(cx) },
			Body: []core.Node{
				a.adwBoxedList(cx,
					a.adwEntryRowFunc(cx, func() string { return locales.AccountNewPassword(cx) }, nil, newPassword, true, ctl.Submit),
					a.adwEntryRowFunc(cx, func() string { return locales.AccountConfirmPassword(cx) }, nil, confirmPassword, true, ctl.Submit),
				),
				a.adwBoxedList(cx,
					a.adwSwitchRowFunc(cx, func() string { return locales.AccountSignOutOtherDevices(cx) }, nil,
						logoutDevices.Get, ctl.Busy.Get, logoutDevices.Set),
				),
				a.uiaPromptView(cx, prompt, func() string { return locales.AccountCurrentPassword(cx) }, ctl.Submit),
			},
			ConfirmLabel: func() string {
				if prompt.usesBrowser() {
					return locales.CommonContinue(cx)
				}
				return locales.AccountChangePassword(cx)
			},
			ConfirmStyle:  adwButtonSuggested,
			ConfirmTestID: "account-change-password-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				next := newPassword.Get()
				switch {
				case next == "":
					return nil, nil
				case next != confirmPassword.Get():
					ctl.ErrText.Set(locales.AccountPasswordMismatch(cx))
					return nil, nil
				}
				auth, ok := prompt.auth()
				if !ok {
					return nil, nil
				}
				logout, svc := logoutDevices.Get(), a.matrix
				return func(ctx context.Context) error {
						return a.changePassword(ctx, svc, next, logout, auth)
					}, func() {
						a.showToast(locales.AccountPasswordChanged(cx))
						if logout && a.ownDevices.list.GetUntracked() != nil {
							a.refreshOwnDevices(cx)
						}
					}
			},
			OnError: func(err error) bool {
				var weak *uia.WeakPasswordError
				switch {
				case prompt.handle(cx, err, ctl.ErrText):
					return true
				case errors.As(err, &weak):
					prompt.reset()
					if weak.Reason == "" {
						ctl.ErrText.Set(locales.AccountPasswordWeak(cx))
					} else {
						ctl.ErrText.Set(locales.AccountPasswordWeakReason(cx, weak.Reason))
					}
					return true
				default:
					return false
				}
			},
		}
	})
}
