// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/theme"
)

func (a *App) deactivateAccount(ctx context.Context, svc *matrix.Service, erase bool, auth *uia.Auth) error {
	if a.deactivateAccountFn != nil {
		return a.deactivateAccountFn(ctx, erase, auth)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.DeactivateAccount(ctx, erase, auth)
}

// deactivateGroup is the Account tab's row that opens the deactivation
// dialog, for accounts Crychic manages. Servers with an account page offer
// deactivation there instead.
func (a *App) deactivateGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.accountVia().clientServer() },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, nil, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.AccountDeactivate(cx) },
					func() string { return locales.AccountDeactivateDesc(cx) },
					a.adwChevronIcon(), a.openDeactivateDialog), "account-deactivate"))
		},
	}
}

// openDeactivateDialog closes the account for good after the user confirms,
// asking for the password or a browser step when the server wants it.
func (a *App) openDeactivateDialog() {
	presentActionPopup(a, "deactivate", struct{}{}, func(ctl *actionPopupCtl[struct{}]) actionPopupSpec {
		cx := ctl.Cx
		erase := core.NewSignal(cx, false)
		prompt := newUIAPrompt(cx)

		// Servers may keep the request from the first attempt for the whole
		// authentication session, so a changed request starts a new one.
		cx.Effect(func() {
			_ = erase.Get()
			cx.Untrack(prompt.reset)
		})

		return actionPopupSpec{
			Title: func() string { return locales.AccountDeactivate(cx) },
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.AccountDeactivateWarning(cx) },
					Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
				},
				a.adwBoxedList(cx,
					a.adwSwitchRowFunc(cx,
						func() string { return locales.AccountDeactivateErase(cx) },
						func() string { return locales.AccountDeactivateEraseDesc(cx) },
						erase.Get, ctl.Busy.Get, erase.Set),
				),
				a.uiaPromptView(cx, prompt, func() string { return locales.AccountCurrentPassword(cx) }, ctl.Submit),
			},
			ConfirmLabel: func() string {
				if prompt.usesBrowser() {
					return locales.CommonContinue(cx)
				}
				return locales.AccountDeactivateConfirm(cx)
			},
			ConfirmStyle:  adwButtonDestructive,
			ConfirmTestID: "account-deactivate-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				auth, ok := prompt.auth()
				if !ok {
					return nil, nil
				}
				eraseData, svc := erase.Get(), a.matrix
				return func(ctx context.Context) error {
						return a.deactivateAccount(ctx, svc, eraseData, auth)
					}, func() {
						a.settingsOpen.Set(false)
						a.showToast(locales.AccountDeactivated(cx))
					}
			},
			OnError: func(err error) bool { return prompt.handle(cx, err, ctl.ErrText) },
		}
	})
}
