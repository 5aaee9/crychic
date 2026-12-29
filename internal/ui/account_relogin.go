// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// reloginService is what the sign-in-again dialog needs from the account.
type reloginService interface {
	ReloginInfo(ctx context.Context) (*matrix.LoginInfo, error)
	ReloginPassword(ctx context.Context, password string) error
	ReloginBrowser(ctx context.Context, info *matrix.LoginInfo, copyFn func(acceptLang string) matrix.AuthCallbackCopy, browser matrix.AuthBrowser) error
}

func (a *App) reloginService() reloginService {
	if a.reloginOverride != nil {
		return a.reloginOverride
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// sessionEnded reports whether the server ended the active account's
// session, which keeps its data until the user signs in again.
func (a *App) sessionEnded() bool {
	a.observeService()
	c := a.conn()
	return c != nil && c.SessionEnded()
}

// reloginErrorText explains why signing in again failed.
func (a *App) reloginErrorText(cx *core.Scope, err error) string {
	switch {
	case errors.Is(err, matrix.ErrReloginOtherDevice):
		return locales.ReloginOtherDevice(cx)
	case errors.Is(err, matrix.ErrReloginOtherUser):
		return locales.ReloginOtherUser(cx, string(a.ownUserID()))
	}
	return a.inlineMatrixError(locales.For(cx), err)
}

// openReloginDialog signs the active account in again on the device it already
// has, with its password or in the browser, whichever the server offers.
func (a *App) openReloginDialog() {
	presentPopup(a, "relogin", struct{}{}, func(cx *core.Scope, _ func() struct{}, dismiss func()) adwPopupSpec {
		svc := a.reloginService()
		sameAccount := a.sameMatrix(a.matrix)
		op := newScopedOp(cx)
		info := core.NewSignal[*matrix.LoginInfo](cx, nil)
		loading := core.NewSignal(cx, svc != nil)
		busy := core.NewSignal(cx, false)
		waitingBrowser := core.NewSignal(cx, false)
		errText := core.NewSignal(cx, "")
		password := core.NewSignal(cx, "")

		working := func() bool { return busy.Get() || waitingBrowser.Get() }
		closeDialog := func() {
			if busy.Get() {
				return
			}
			op.Cancel()
			waitingBrowser.Set(false)
			dismiss()
		}

		if svc == nil {
			errText.Set(a.reloginErrorText(cx, matrix.ErrReloginUnavailable))
		} else {
			startScopedOp(op, 0, svc.ReloginInfo, func(got *matrix.LoginInfo, err error) {
				loading.Set(false)
				if !sameAccount() {
					return
				}
				if err != nil {
					errText.Set(a.reloginErrorText(cx, err))
					return
				}
				info.Set(got)
			})
		}

		finished := func(err error) {
			switch {
			case errors.Is(err, context.Canceled):
			case err != nil:
				errText.Set(a.reloginErrorText(cx, err))
			default:
				dismiss()
				a.showToast(locales.LoginSignedIn(cx))
			}
		}

		signInPassword := func() {
			pw := password.Get()
			got := info.Get()
			if pw == "" || working() || got == nil || !got.SupportsPassword || svc == nil || !sameAccount() {
				return
			}
			errText.Set("")
			runScopedOp(cx, scopedOpOptions{
				Busy:   busy,
				Guard:  sameAccount,
				Work:   func(ctx context.Context) error { return svc.ReloginPassword(ctx, pw) },
				OnDone: finished,
			})
		}

		signInBrowser := func() {
			got := info.Get()
			if got == nil || working() || svc == nil || !sameAccount() {
				return
			}
			lang, browser := i18n.Language(cx), a.authBrowser(cx)
			waitingBrowser.Set(true)
			errText.Set("")
			op.Start(0, func(ctx context.Context) error {
				return svc.ReloginBrowser(ctx, got, func(acceptLang string) matrix.AuthCallbackCopy {
					return authCallbackCopyFor(lang, acceptLang)
				}, browser)
			}, func(err error) {
				waitingBrowser.Set(false)
				if sameAccount() {
					finished(err)
				}
			})
		}

		supportsPassword := func() bool {
			got := info.Get()
			return got != nil && got.SupportsPassword
		}
		supportsBrowser := func() bool {
			got := info.Get()
			return got != nil && got.SupportsBrowser()
		}
		secondary := func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary} }

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string { return locales.ReloginTitle(cx) },
			Width:     uiPt(400),
			Body: []core.Node{
				core.View{
					Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.ReloginIntro(cx, string(a.ownUserID())) },
							StyleFunc:   secondary,
						},
						core.Show{
							When: loading.Get,
							Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: func() string { return locales.ReloginChecking(cx) }, StyleFunc: secondary}
							},
						},
						core.Show{
							When: supportsPassword,
							Then: func(cx *core.Scope) core.Node {
								return a.adwBoxedList(cx,
									a.adwEntryRowFunc(cx, func() string { return locales.LoginPassword(cx) }, nil, password, true, signInPassword),
								)
							},
						},
						core.Show{
							When: supportsBrowser,
							Then: func(cx *core.Scope) core.Node {
								return withTestID(a.adwCompactButtonBusy(cx, func() string {
									if waitingBrowser.Get() {
										return locales.LoginWaitingForBrowser(cx)
									}
									return locales.LoginContinueInBrowser(cx)
								}, adwButtonRegular, busy.Get, waitingBrowser.Get, signInBrowser), "relogin-browser")
							},
						},
						a.inlineError(errText),
					},
				},
			},
			Footer: []core.Node{
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				core.Show{
					When: supportsPassword,
					Then: func(cx *core.Scope) core.Node {
						return withTestID(a.adwCompactButtonBusy(cx, func() string { return locales.ReloginSignIn(cx) }, adwButtonSuggested,
							func() bool { return password.Get() == "" || waitingBrowser.Get() }, busy.Get, signInPassword), "relogin-password")
					},
				},
			},
		}
	})
}
