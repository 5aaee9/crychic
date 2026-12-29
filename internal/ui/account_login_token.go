// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/theme"
)

func (a *App) generateLoginToken(ctx context.Context, svc *matrix.Service, auth *uia.Auth) (matrix.LoginToken, error) {
	if a.generateLoginTokenFn != nil {
		return a.generateLoginTokenFn(ctx, auth)
	}
	if svc == nil {
		return matrix.LoginToken{}, mxerr.ErrClientUnavailable
	}
	return svc.GenerateLoginToken(ctx, auth)
}

// canGetLoginToken reports whether the server lets this account create
// codes that log another device in (m.get_login_token).
func (a *App) canGetLoginToken() bool {
	a.observeService()
	return a.serverCapabilities().CanGetLoginToken
}

// loginTokenGroup is the Devices page row that opens the dialog giving a
// code to log in on another device. Servers that do not allow it get none.
func (a *App) loginTokenGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: a.canGetLoginToken,
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, nil, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.LoginTokenAction(cx) },
					func() string { return locales.LoginTokenActionDesc(cx) },
					a.adwChevronIcon(), a.openLoginTokenDialog), "devices-login-token"))
		},
	}
}

// loginTokenCountdown is what the dialog shows for the time left: whole
// seconds rounded up, so it never reads 0:00 while the code still works.
func loginTokenCountdown(left time.Duration) string {
	secs := (left + time.Second - 1) / time.Second
	return formatMediaDuration(secs * time.Second)
}

// openLoginTokenDialog asks the server for a single-use code, after the password
// or a browser step it asks for each time, and shows the code with the time
// left until the server stops accepting it.
func (a *App) openLoginTokenDialog() {
	presentPopup(a, "login-token", struct{}{}, func(cx *core.Scope, _ func() struct{}, dismiss func()) adwPopupSpec {
		busy := core.NewSignal(cx, false)
		errText := core.NewSignal(cx, "")
		token := core.NewSignal[*matrix.LoginToken](cx, nil)
		clock := core.NewSignal(cx, time.Time{})
		prompt := newUIAPrompt(cx)

		// While a code shows, the clock ticks each second until it expires.
		countdown := newScopeTimer(cx)
		cx.Effect(func() {
			countdown.Cancel()
			tok := token.Get()
			if tok == nil {
				return
			}
			var tick func()
			tick = func() {
				now := a.now()
				clock.Set(now)
				if tok.Expired(now) {
					return
				}
				wait := tok.Remaining(now) % time.Second
				if wait == 0 {
					wait = time.Second
				}
				countdown.After(wait, tick)
			}
			cx.Untrack(tick)
		})

		expired := func() bool {
			tok := token.Get()
			return tok != nil && tok.Expired(clock.Get())
		}
		showing := func() bool { return token.Get() != nil }

		closeDialog := func() {
			if busy.Get() {
				return
			}
			dismiss()
		}

		request := func() {
			if busy.Get() {
				return
			}
			if token.Get() != nil {
				// A new code needs authentication again.
				errText.Set("")
				token.Set(nil)
				prompt.reset()
			}
			auth, ok := prompt.auth()
			if !ok {
				return
			}
			busy.Set(true)
			errText.Set("")
			svc := a.matrix
			go func() {
				tok, err := a.generateLoginToken(context.Background(), svc, auth)
				cx.Post(func() {
					busy.Set(false)
					switch {
					case prompt.handle(cx, err, errText):
					case err != nil:
						prompt.reset()
						errText.Set(a.inlineMatrixError(locales.For(cx), err))
					case !a.hasModal("login-token"):
						// Closed while waiting: the code is not shown, so it is dropped.
					default:
						prompt.reset()
						clock.Set(a.now())
						token.Set(&tok)
					}
				})
			}()
		}

		codeView := func(cx *core.Scope) core.Node {
			code := func() string {
				if tok := token.Get(); tok != nil {
					return tok.Token
				}
				return ""
			}
			return core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8), Padding: core.Edges{Top: uiPt(4), Bottom: uiPt(4)}},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							withTestID(core.Text{
								ContentFunc: code,
								Selectable:  core.SelectableOn,
								StyleFunc: func() core.Style {
									color := a.roles().Text
									if expired() {
										color = a.roles().TextMuted
									}
									return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(18), FontWeight: core.FontWeightBold, Color: color, TextAlign: core.TextAlignCenter}
								},
							}, "login-token-code"),
							core.Show{
								When: func() bool { return !expired() },
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.LoginTokenCopy(cx) }, nil, func() {
										cx.SetClipboard(code())
										a.showToast(locales.LoginTokenCopied(cx))
									})
								},
							},
						},
					},
					withTestID(core.Text{
						ContentFunc: func() string {
							tok := token.Get()
							if tok == nil {
								return ""
							}
							now := clock.Get()
							if tok.Expired(now) {
								return locales.LoginTokenExpired(cx)
							}
							return locales.LoginTokenExpiresIn(cx, loginTokenCountdown(tok.Remaining(now)))
						},
						Style: core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
					}, "login-token-expiry"),
				},
			}
		}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string { return locales.LoginTokenAction(cx) },
			Width:     uiPt(400),
			Body: []core.Node{
				core.View{
					Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.LoginTokenDesc(cx) },
							Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
						},
						core.Show{When: showing, Then: codeView},
						a.uiaPromptView(cx, prompt, nil, request),
						a.inlineError(errText),
					},
				},
			},
			Footer: []core.Node{
				core.Show{
					When: func() bool { return showing() && !expired() },
					Then: func(cx *core.Scope) core.Node {
						return withTestID(a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closeDialog), "login-token-close")
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Group{
							a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
							withTestID(a.adwCompactButtonBusy(cx, func() string {
								switch {
								case prompt.usesBrowser():
									return locales.CommonContinue(cx)
								case expired():
									return locales.LoginTokenGetNew(cx)
								}
								return locales.LoginTokenGet(cx)
							}, adwButtonSuggested, nil, busy.Get, request), "login-token-get"),
						}
					},
				},
			},
		}
	})
}
