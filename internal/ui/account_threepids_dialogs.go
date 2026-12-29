// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"

	"crychic/internal/locales"
	"crychic/internal/matrix/identity"
	"crychic/internal/theme"
)

// openAddThreePIDDialog adds an email address or phone number in two steps:
// the server sends a link or a code to the address, then the confirmed
// address is added, asking for the password or a browser step when the
// server wants it.
func (a *App) openAddThreePIDDialog(initial identity.ThreePIDMedium) {
	if initial == "" {
		return
	}
	presentActionPopup(a, "add-threepid", initial, func(ctl *actionPopupCtl[identity.ThreePIDMedium]) actionPopupSpec {
		cx := ctl.Cx
		address := core.NewSignal(cx, "")
		code := core.NewSignal(cx, "")
		validation := core.NewSignal[*identity.ThreePIDValidation](cx, nil)
		sentTo := core.NewSignal(cx, "")
		codeAccepted := core.NewSignal(cx, false)
		uia := newUIAPrompt(cx)

		phone := func() bool { return ctl.Target() == identity.ThreePIDPhone }
		sent := func() bool { return validation.Get() != nil }

		return actionPopupSpec{
			Title: func() string {
				if phone() {
					return locales.AccountAddPhone(cx)
				}
				return locales.AccountAddEmail(cx)
			},
			Body: []core.Node{
				core.Show{
					When: func() bool { return !sent() },
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx,
							a.adwEntryRowFunc(cx,
								func() string {
									if phone() {
										return locales.AccountPhoneNumber(cx)
									}
									return locales.AccountEmailAddress(cx)
								},
								func() string {
									if phone() {
										return locales.AccountPhoneHint(cx)
									}
									return ""
								},
								address, false, ctl.Submit),
						)
					},
				},
				core.Show{
					When: sent,
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								if phone() {
									return locales.AccountCodeSent(cx, sentTo.Get())
								}
								return locales.AccountEmailSent(cx, sentTo.Get())
							},
							Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
						}
					},
				},
				core.Show{
					When: func() bool { return sent() && phone() && !codeAccepted.Get() },
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx,
							a.adwEntryRowFunc(cx, func() string { return locales.AccountCode(cx) }, nil, code, false, ctl.Submit))
					},
				},
				a.uiaPromptView(cx, uia, nil, ctl.Submit),
			},
			ConfirmLabel: func() string {
				switch {
				case !sent() && phone():
					return locales.AccountSendCode(cx)
				case !sent():
					return locales.AccountSendLink(cx)
				case phone():
					return locales.AccountAdd(cx)
				default:
					return locales.CommonContinue(cx)
				}
			},
			ConfirmStyle:  adwButtonSuggested,
			ConfirmTestID: "account-add-threepid-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				backend := a.threePIDBackend()
				if backend == nil {
					return nil, nil
				}
				isPhone := phone()
				if v := validation.Get(); v != nil {
					auth, ok := uia.auth()
					if !ok {
						return nil, nil
					}
					needCode := isPhone && !codeAccepted.Get()
					otp := strings.TrimSpace(code.Get())
					if needCode && otp == "" {
						return nil, nil
					}
					return func(ctx context.Context) error {
							if needCode {
								if err := backend.SubmitPhoneCode(ctx, v, otp); err != nil {
									return err
								}
								cx.Post(func() { codeAccepted.Set(true) })
							}
							return backend.AddThreePID(ctx, v, auth)
						}, func() {
							if isPhone {
								a.showToast(locales.AccountPhoneAdded(cx))
							} else {
								a.showToast(locales.AccountEmailAdded(cx))
							}
							a.refreshThreePIDs(cx)
						}
				}
				addr := strings.TrimSpace(address.Get())
				if addr == "" {
					return nil, nil
				}
				var v *identity.ThreePIDValidation
				ctl.Run(0, func(ctx context.Context) (err error) {
					if isPhone {
						v, err = backend.RequestPhoneValidation(ctx, addr)
					} else {
						v, err = backend.RequestEmailValidation(ctx, addr)
					}
					return err
				}, func(err error) {
					if err != nil {
						ctl.ErrText.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					validation.Set(v)
					sentTo.Set(addr)
				})
				return nil, nil
			},
			OnError: func(err error) bool { return uia.handle(cx, err, ctl.ErrText) },
		}
	})
}

// openRemoveThreePIDDialog confirms removing an address from the account.
func (a *App) openRemoveThreePIDDialog(initial identity.ThreePID) {
	presentActionPopup(a, "remove-threepid", initial, func(ctl *actionPopupCtl[identity.ThreePID]) actionPopupSpec {
		cx := ctl.Cx
		return actionPopupSpec{
			Title: func() string {
				if ctl.Target().Medium == identity.ThreePIDPhone {
					return locales.AccountRemovePhone(cx)
				}
				return locales.AccountRemoveEmail(cx)
			},
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.AccountRemoveConfirm(cx, threePIDDisplay(ctl.Target())) },
					Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
				},
			},
			ConfirmLabel:  func() string { return locales.AccountRemove(cx) },
			ConfirmStyle:  adwButtonDestructive,
			ConfirmTestID: "account-remove-threepid-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				backend := a.threePIDBackend()
				if backend == nil {
					return nil, nil
				}
				p := ctl.Target()
				return func(ctx context.Context) error { return backend.DeleteThreePID(ctx, p) }, func() {
					a.showToast(locales.AccountRemoved(cx, threePIDDisplay(p)))
					a.refreshThreePIDs(cx)
				}
			},
		}
	})
}

// openBindThreePIDDialog verifies ownership of an account address with the
// configured identity server and publishes it for discovery.
func (a *App) openBindThreePIDDialog(initial identity.ThreePID) {
	presentActionPopup(a, "bind-threepid", initial, func(ctl *actionPopupCtl[identity.ThreePID]) actionPopupSpec {
		cx := ctl.Cx
		code := core.NewSignal(cx, "")
		validation := core.NewSignal[*identity.ThreePIDValidation](cx, nil)
		codeAccepted := core.NewSignal(cx, false)

		phone := func() bool { return ctl.Target().Medium == identity.ThreePIDPhone }
		display := func() string { return threePIDDisplay(ctl.Target()) }
		sent := func() bool { return validation.Get() != nil }

		handleTerms := func(err error) bool {
			var termsErr *identity.IdentityTermsRequiredError
			if errors.As(err, &termsErr) {
				a.openIdentityTerms(termsErr, ctl.Submit)
				return true
			}
			return false
		}

		return actionPopupSpec{
			Title: func() string { return locales.AccountDiscoveryBindTitle(cx) },
			Body: []core.Node{
				core.Show{
					When: func() bool { return !sent() },
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								if phone() {
									return locales.AccountDiscoveryBindPhoneDesc(cx, display())
								}
								return locales.AccountDiscoveryBindEmailDesc(cx, display())
							},
							Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
						}
					},
				},
				core.Show{
					When: sent,
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								if phone() {
									return locales.AccountCodeSent(cx, display())
								}
								return locales.AccountEmailSent(cx, display())
							},
							Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
						}
					},
				},
				core.Show{
					When: func() bool { return sent() && phone() && !codeAccepted.Get() },
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx,
							a.adwEntryRowFunc(cx, func() string { return locales.AccountCode(cx) }, nil, code, false, ctl.Submit))
					},
				},
			},
			ConfirmLabel: func() string {
				switch {
				case !sent() && phone():
					return locales.AccountSendCode(cx)
				case !sent():
					return locales.AccountSendLink(cx)
				case phone():
					return locales.AccountDiscoveryShare(cx)
				default:
					return locales.CommonContinue(cx)
				}
			},
			ConfirmStyle:  adwButtonSuggested,
			ConfirmTestID: "account-bind-threepid-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				backend := a.identityDiscoveryBackend()
				if backend == nil {
					return nil, nil
				}
				p, locale := ctl.Target(), i18n.Language(cx)
				if v := validation.Get(); v != nil {
					needCode := p.Medium == identity.ThreePIDPhone && !codeAccepted.Get()
					otp := strings.TrimSpace(code.Get())
					if needCode && otp == "" {
						return nil, nil
					}
					return func(ctx context.Context) error {
							if needCode {
								if err := backend.SubmitIdentityPhoneCode(ctx, v, otp, locale); err != nil {
									return err
								}
								cx.Post(func() { codeAccepted.Set(true) })
							}
							return backend.BindThreePID(ctx, v, locale)
						}, func() {
							a.setThreePIDDiscoveryBound(p, true)
							a.showToast(locales.AccountDiscoveryBound(cx, threePIDDisplay(p)))
						}
				}
				var v *identity.ThreePIDValidation
				ctl.Run(0, func(ctx context.Context) (err error) {
					if p.Medium == identity.ThreePIDPhone {
						v, err = backend.RequestIdentityPhoneValidation(ctx, threePIDDisplay(p), locale)
					} else {
						v, err = backend.RequestIdentityEmailValidation(ctx, p.Address, locale)
					}
					return err
				}, func(err error) {
					switch {
					case err == nil:
						validation.Set(v)
					case handleTerms(err):
					default:
						ctl.ErrText.Set(a.inlineMatrixError(locales.For(cx), err))
					}
				})
				return nil, nil
			},
			OnError: handleTerms,
		}
	})
}
