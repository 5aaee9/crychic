// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"

	"crychic/internal/locales"
	"crychic/internal/matrix/identity"
)

// addThreePIDDialog adds an email address or phone number in two steps:
// the server sends a link or a code to the address, then the confirmed
// address is added, asking for the password or a browser step when the
// server wants it.
func (a *App) addThreePIDDialog(cx *core.Scope) core.Node {
	st := a.threePID
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	address := core.NewSignal(cx, "")
	code := core.NewSignal(cx, "")
	// validation is the confirmation the server started; nil on the first step.
	validation := core.NewSignal[*identity.ThreePIDValidation](cx, nil)
	// sentTo is the address the link or code went to.
	sentTo := core.NewSignal(cx, "")
	// codeAccepted keeps a phone code from being sent twice when adding the
	// number then needs authentication.
	codeAccepted := core.NewSignal(cx, false)
	uia := newUIAPrompt(cx)

	phone := func() bool { return st.adding.Get() == identity.ThreePIDPhone }

	reset := func() {
		errText.Set("")
		address.Set("")
		code.Set("")
		validation.Set(nil)
		sentTo.Set("")
		codeAccepted.Set(false)
		uia.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		st.adding.Set("")
		reset()
	}
	run := func(work func() error, done func(err error)) {
		busy.Set(true)
		errText.Set("")
		go func() {
			err := work()
			cx.Post(func() {
				busy.Set(false)
				done(err)
			})
		}()
	}

	send := func(backend threePIDBackend) {
		addr := strings.TrimSpace(address.Get())
		if addr == "" {
			return
		}
		isPhone := phone()
		var v *identity.ThreePIDValidation
		run(func() (err error) {
			if isPhone {
				v, err = backend.RequestPhoneValidation(context.Background(), addr)
			} else {
				v, err = backend.RequestEmailValidation(context.Background(), addr)
			}
			return err
		}, func(err error) {
			if err != nil {
				errText.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			validation.Set(v)
			sentTo.Set(addr)
		})
	}

	add := func(backend threePIDBackend, v *identity.ThreePIDValidation) {
		auth, ok := uia.auth()
		if !ok {
			return
		}
		isPhone := phone()
		needCode := isPhone && !codeAccepted.Get()
		otp := strings.TrimSpace(code.Get())
		if needCode && otp == "" {
			return
		}
		run(func() error {
			if needCode {
				if err := backend.SubmitPhoneCode(context.Background(), v, otp); err != nil {
					return err
				}
				cx.Post(func() { codeAccepted.Set(true) })
			}
			return backend.AddThreePID(context.Background(), v, auth)
		}, func(err error) {
			switch {
			case uia.handle(cx, err, errText):
			case err != nil:
				errText.Set(a.inlineMatrixError(locales.For(cx), err))
			default:
				st.adding.Set("")
				reset()
				if isPhone {
					a.showToast(locales.AccountPhoneAdded(cx))
				} else {
					a.showToast(locales.AccountEmailAdded(cx))
				}
				a.refreshThreePIDs(cx)
			}
		})
	}

	confirm := func() {
		backend := a.threePIDBackend()
		if busy.Get() || backend == nil {
			return
		}
		if v := validation.Get(); v != nil {
			add(backend, v)
		} else {
			send(backend)
		}
	}

	sent := func() bool { return validation.Get() != nil }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return st.adding.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if phone() {
				return locales.AccountAddPhone(cx)
			}
			return locales.AccountAddEmail(cx)
		},
		Width: uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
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
									address, false, confirm),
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
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
								},
							}
						},
					},
					core.Show{
						When: func() bool { return sent() && phone() && !codeAccepted.Get() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx, func() string { return locales.AccountCode(cx) }, nil, code, false, confirm))
						},
					},
					a.uiaPromptView(cx, uia, nil, confirm),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButtonBusy(cx, func() string {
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
			}, adwButtonSuggested, nil, busy.Get, confirm), "account-add-threepid-confirm"),
		},
	})
}

// removeThreePIDDialog confirms removing an address from the account.
func (a *App) removeThreePIDDialog(cx *core.Scope) core.Node {
	st := a.threePID
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	closeDialog := func() {
		if busy.Get() {
			return
		}
		st.removing.Set(nil)
		errText.Set("")
	}
	confirm := func() {
		p := st.removing.Get()
		backend := a.threePIDBackend()
		if busy.Get() || p == nil || backend == nil {
			return
		}
		target := *p
		busy.Set(true)
		errText.Set("")
		go func() {
			err := backend.DeleteThreePID(context.Background(), target)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				st.removing.Set(nil)
				a.showToast(locales.AccountRemoved(cx, threePIDDisplay(target)))
				a.refreshThreePIDs(cx)
			})
		}()
	}
	display := func() string {
		if p := st.removing.Get(); p != nil {
			return threePIDDisplay(*p)
		}
		return ""
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return st.removing.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if p := st.removing.Get(); p != nil && p.Medium == identity.ThreePIDPhone {
				return locales.AccountRemovePhone(cx)
			}
			return locales.AccountRemoveEmail(cx)
		},
		Width: uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.AccountRemoveConfirm(cx, display()) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
						},
					},
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButtonBusy(cx, func() string { return locales.AccountRemove(cx) }, adwButtonDestructive, nil, busy.Get, confirm), "account-remove-threepid-confirm"),
		},
	})
}

// bindThreePIDDialog verifies ownership of an account address with the
// configured identity server and publishes it for discovery.
func (a *App) bindThreePIDDialog(cx *core.Scope) core.Node {
	st := a.threePID
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	code := core.NewSignal(cx, "")
	validation := core.NewSignal[*identity.ThreePIDValidation](cx, nil)
	codeAccepted := core.NewSignal(cx, false)

	phone := func() bool {
		p := st.binding.Get()
		return p != nil && p.Medium == identity.ThreePIDPhone
	}
	display := func() string {
		if p := st.binding.Get(); p != nil {
			return threePIDDisplay(*p)
		}
		return ""
	}
	reset := func() {
		errText.Set("")
		code.Set("")
		validation.Set(nil)
		codeAccepted.Set(false)
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		st.binding.Set(nil)
		reset()
	}

	var send func()
	send = func() {
		p := st.binding.Get()
		backend := a.identityDiscoveryBackend()
		if busy.Get() || p == nil || backend == nil {
			return
		}
		target := *p
		locale := i18n.Language(cx)
		busy.Set(true)
		errText.Set("")
		go func() {
			var v *identity.ThreePIDValidation
			var err error
			if target.Medium == identity.ThreePIDPhone {
				v, err = backend.RequestIdentityPhoneValidation(context.Background(), threePIDDisplay(target), locale)
			} else {
				v, err = backend.RequestIdentityEmailValidation(context.Background(), target.Address, locale)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					var termsErr *identity.IdentityTermsRequiredError
					if errors.As(err, &termsErr) {
						a.openIdentityTerms(termsErr, send)
						return
					}
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				validation.Set(v)
			})
		}()
	}

	var bind func()
	bind = func() {
		p := st.binding.Get()
		v := validation.Get()
		backend := a.identityDiscoveryBackend()
		if busy.Get() || p == nil || v == nil || backend == nil {
			return
		}
		target := *p
		isPhone := target.Medium == identity.ThreePIDPhone
		needCode := isPhone && !codeAccepted.Get()
		otp := strings.TrimSpace(code.Get())
		if needCode && otp == "" {
			return
		}
		locale := i18n.Language(cx)
		busy.Set(true)
		errText.Set("")
		go func() {
			var err error
			if needCode {
				err = backend.SubmitIdentityPhoneCode(context.Background(), v, otp, locale)
				if err == nil {
					cx.Post(func() { codeAccepted.Set(true) })
				}
			}
			if err == nil {
				err = backend.BindThreePID(context.Background(), v, locale)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					var termsErr *identity.IdentityTermsRequiredError
					if errors.As(err, &termsErr) {
						a.openIdentityTerms(termsErr, bind)
						return
					}
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				st.binding.Set(nil)
				reset()
				a.setThreePIDDiscoveryBound(target, true)
				a.showToast(locales.AccountDiscoveryBound(cx, threePIDDisplay(target)))
			})
		}()
	}

	confirm := func() {
		if validation.Get() != nil {
			bind()
		} else {
			send()
		}
	}
	sent := func() bool { return validation.Get() != nil }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return st.binding.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.AccountDiscoveryBindTitle(cx) },
		Width:     uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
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
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
								},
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
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
								},
							}
						},
					},
					core.Show{
						When: func() bool { return sent() && phone() && !codeAccepted.Get() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx, func() string { return locales.AccountCode(cx) }, nil, code, false, confirm))
						},
					},
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButtonBusy(cx, func() string {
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
			}, adwButtonSuggested, nil, busy.Get, confirm), "account-bind-threepid-confirm"),
		},
	})
}
