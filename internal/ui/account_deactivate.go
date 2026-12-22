// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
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
					a.adwChevronIcon(), func() { a.deactivateOpen.Set(true) }), "account-deactivate"))
		},
	}
}

// deactivateDialog closes the account for good after the user confirms,
// asking for the password or a browser step when the server wants it.
func (a *App) deactivateDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	erase := core.NewSignal(cx, false)
	prompt := newUIAPrompt(cx)

	// Servers may keep the request from the first attempt for the whole
	// authentication session, so a changed request starts a new one.
	cx.Effect(func() {
		_ = erase.Get()
		cx.Untrack(prompt.reset)
	})

	reset := func() {
		errText.Set("")
		erase.Set(false)
		prompt.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.deactivateOpen.Set(false)
		reset()
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		auth, ok := prompt.auth()
		if !ok {
			return
		}
		eraseData := erase.Get()
		busy.Set(true)
		errText.Set("")
		svc := a.matrix
		go func() {
			err := a.deactivateAccount(context.Background(), svc, eraseData, auth)
			cx.Post(func() {
				busy.Set(false)
				switch {
				case prompt.handle(cx, err, errText):
				case err != nil:
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
				default:
					a.deactivateOpen.Set(false)
					reset()
					a.settingsOpen.Set(false)
					a.showToast(locales.AccountDeactivated(cx))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.deactivateOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.AccountDeactivate(cx) },
		Width:     uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.AccountDeactivateWarning(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
						},
					},
					a.adwBoxedList(cx,
						a.adwSwitchRowFunc(cx,
							func() string { return locales.AccountDeactivateErase(cx) },
							func() string { return locales.AccountDeactivateEraseDesc(cx) },
							erase.Get, busy.Get, erase.Set),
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
				return locales.AccountDeactivateConfirm(cx)
			}, adwButtonDestructive, nil, busy.Get, confirm), "account-deactivate-confirm"),
		},
	})
}
