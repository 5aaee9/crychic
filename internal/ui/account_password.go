// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/base"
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
					a.adwChevronIcon(), func() { a.changePasswordOpen.Set(true) }), "account-change-password"))
		},
	}
}

// changePasswordDialog sets a new password, asking for the current one or a
// browser step when the server wants it.
func (a *App) changePasswordDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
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

	reset := func() {
		errText.Set("")
		newPassword.Set("")
		confirmPassword.Set("")
		logoutDevices.Set(true)
		prompt.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.changePasswordOpen.Set(false)
		reset()
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		next := newPassword.Get()
		switch {
		case next == "":
			return
		case next != confirmPassword.Get():
			errText.Set(locales.AccountPasswordMismatch(cx))
			return
		}
		auth, ok := prompt.auth()
		if !ok {
			return
		}
		logout := logoutDevices.Get()
		busy.Set(true)
		errText.Set("")
		svc := a.matrix
		go func() {
			err := a.changePassword(context.Background(), svc, next, logout, auth)
			cx.Post(func() {
				busy.Set(false)
				var weak *uia.WeakPasswordError
				switch {
				case prompt.handle(cx, err, errText):
				case errors.As(err, &weak):
					prompt.reset()
					if weak.Reason == "" {
						errText.Set(locales.AccountPasswordWeak(cx))
					} else {
						errText.Set(locales.AccountPasswordWeakReason(cx, weak.Reason))
					}
				case err != nil:
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
				default:
					a.changePasswordOpen.Set(false)
					reset()
					a.showToast(locales.AccountPasswordChanged(cx))
					if logout && a.ownDevices.list.GetUntracked() != nil {
						a.refreshOwnDevices(cx)
					}
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.changePasswordOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.AccountChangePassword(cx) },
		Width:     uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.AccountNewPassword(cx) }, nil, newPassword, true, confirm),
						a.adwEntryRowFunc(cx, func() string { return locales.AccountConfirmPassword(cx) }, nil, confirmPassword, true, confirm),
					),
					a.adwBoxedList(cx,
						a.adwSwitchRowFunc(cx, func() string { return locales.AccountSignOutOtherDevices(cx) }, nil,
							logoutDevices.Get, busy.Get, logoutDevices.Set),
					),
					a.uiaPromptView(cx, prompt, func() string { return locales.AccountCurrentPassword(cx) }, confirm),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButtonBusy(cx, func() string {
				if prompt.usesBrowser() {
					return locales.CommonContinue(cx)
				}
				return locales.AccountChangePassword(cx)
			}, adwButtonSuggested, nil, busy.Get, confirm), "account-change-password-confirm"),
		},
	})
}
