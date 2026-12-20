// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync"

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
	ReloginBrowser(ctx context.Context, info *matrix.LoginInfo, copyFn func(acceptLang string) matrix.AuthCallbackCopy, openURL func(string)) error
}

func (a *App) reloginService() reloginService {
	if a.reloginOverride != nil {
		return a.reloginOverride
	}
	return a.matrix
}

// sessionEnded reports whether the server ended the active account's
// session, which keeps its data until the user signs in again.
func (a *App) sessionEnded() bool {
	_ = a.rev.Get()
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

// reloginDialog signs the active account in again on the device it already
// has, with its password or in the browser, whichever the server offers.
func (a *App) reloginDialog(cx *core.Scope) core.Node {
	info := core.NewSignal[*matrix.LoginInfo](cx, nil)
	loading := core.NewSignal(cx, false)
	busy := core.NewSignal(cx, false)
	waitingBrowser := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")

	var cancelMu sync.Mutex
	var cancelWait context.CancelFunc
	// attempt identifies the current request, so a result that arrives after
	// the dialog closed or a newer request started is dropped.
	attempt := 0

	working := func() bool { return busy.Get() || waitingBrowser.Get() }
	stopWait := func() {
		cancelMu.Lock()
		if cancelWait != nil {
			cancelWait()
			cancelWait = nil
		}
		cancelMu.Unlock()
	}
	reset := func() {
		attempt++
		stopWait()
		info.Set(nil)
		loading.Set(false)
		busy.Set(false)
		waitingBrowser.Set(false)
		errText.Set("")
		password.Set("")
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.reloginOpen.Set(false)
		reset()
	}
	cx.Cleanup(stopWait)

	// Ask the server how to sign in each time the dialog opens.
	cx.Effect(func() {
		if !a.reloginOpen.Get() {
			return
		}
		svc := a.reloginService()
		cx.Untrack(func() {
			attempt++
			n := attempt
			loading.Set(true)
			errText.Set("")
			go func() {
				got, err := svc.ReloginInfo(context.Background())
				cx.Post(func() {
					if n != attempt {
						return
					}
					loading.Set(false)
					if err != nil {
						errText.Set(a.reloginErrorText(cx, err))
						return
					}
					info.Set(got)
				})
			}()
		})
	})

	finished := func(n int, err error) {
		if n != attempt {
			return
		}
		busy.Set(false)
		waitingBrowser.Set(false)
		switch {
		case errors.Is(err, context.Canceled):
		case err != nil:
			errText.Set(a.reloginErrorText(cx, err))
		default:
			a.reloginOpen.Set(false)
			reset()
			a.showToast(locales.LoginSignedIn(cx))
		}
	}

	signInPassword := func() {
		pw := password.Get()
		if pw == "" || working() || info.Get() == nil || !info.Get().SupportsPassword {
			return
		}
		svc := a.reloginService()
		attempt++
		n := attempt
		busy.Set(true)
		errText.Set("")
		go func() {
			err := svc.ReloginPassword(context.Background(), pw)
			cx.Post(func() { finished(n, err) })
		}()
	}

	signInBrowser := func() {
		got := info.Get()
		if got == nil || working() {
			return
		}
		svc := a.reloginService()
		lang := i18n.Language(cx)
		ctx, cancel := context.WithCancel(context.Background())
		cancelMu.Lock()
		cancelWait = cancel
		cancelMu.Unlock()
		attempt++
		n := attempt
		waitingBrowser.Set(true)
		errText.Set("")
		go func() {
			defer cancel()
			err := svc.ReloginBrowser(ctx, got, func(acceptLang string) matrix.AuthCallbackCopy {
				return authCallbackCopyFor(lang, acceptLang)
			}, func(authURL string) {
				cx.Post(func() { cx.OpenURL(authURL, nil) })
			})
			cx.Post(func() { finished(n, err) })
		}()
	}

	supportsPassword := func() bool { return info.Get() != nil && info.Get().SupportsPassword }
	supportsBrowser := func() bool { return info.Get() != nil && info.Get().SupportsBrowser() }
	secondary := func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary} }

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.reloginOpen.Get,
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
	})
}
