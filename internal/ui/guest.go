// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// isGuestAccount reports whether the active account is a Matrix guest session.
func (a *App) isGuestAccount() bool {
	if a == nil || a.store == nil {
		return false
	}
	_ = a.rev.Get()
	var guest bool
	a.store.WithRLock(func(st *state.Store) {
		guest = st.Account.LoggedIn && st.Account.IsGuest
	})
	return guest
}

// guestBadgePill renders a neutral monochrome pill identifying a guest account.
func (a *App) guestBadgePill(cx *core.Scope) core.Node {
	return core.View{
		TestID: "guest-badge",
		StyleFunc: func() core.Style {
			return core.Style{
				Padding:      edgesXY(uiPt(6), 1),
				CornerRadius: uiPt(999),
				Background:   a.roles().Fill,
				FlexShrink:   core.NoShrink,
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.GuestBadge(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(10.5),
						FontWeight: core.FontWeightSemibold,
						Color:      a.roles().TextSecondary,
					}
				},
			},
		},
	}
}

// guestUpgradeBanner displays a subtle bar at the top of the workspace while
// signed in as a guest, offering a direct path to upgrade to a full account.
func (a *App) guestUpgradeBanner(cx *core.Scope) core.Node {
	return core.Show{
		When: a.isGuestAccount,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "guest-upgrade-banner",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         uiPt(10),
						Padding:     edgesXY(uiPt(14), uiPt(8)),
						FlexShrink:  core.NoShrink,
						Background:  p.Card,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.User(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.GuestBannerMessage(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().Text}
						},
					},
					withTestID(
						a.adwCompactButton(cx, func() string { return locales.GuestUpgradeAction(cx) }, adwButtonSuggested, func() {
							a.guestUpgradeOpen.Set(true)
						}),
						"guest-banner-upgrade",
					),
				},
			}
		},
	}
}

// guestUpgradeDialog upgrades the active guest session to a registered account
// on the same homeserver, handling UIAA stages when required.
func (a *App) guestUpgradeDialog(cx *core.Scope) core.Node {
	password := core.NewSignal(cx, "")
	confirmPassword := core.NewSignal(cx, "")
	token := core.NewSignal(cx, "")
	prompt := core.NewSignal[*matrix.RegisterUIARequiredError](cx, nil)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	var cancelMu sync.Mutex
	var cancelReq context.CancelFunc
	attempt := 0

	stopReq := func() {
		cancelMu.Lock()
		if cancelReq != nil {
			cancelReq()
			cancelReq = nil
		}
		cancelMu.Unlock()
	}
	reset := func() {
		attempt++
		stopReq()
		password.Set("")
		confirmPassword.Set("")
		token.Set("")
		prompt.Set(nil)
		busy.Set(false)
		errText.Set("")
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.guestUpgradeOpen.Set(false)
		reset()
	}
	cx.Cleanup(stopReq)

	serverName := func() string {
		if srv := a.ownHomeserver(); srv != "" {
			return srv
		}
		var hs string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { hs = st.Account.HomeserverURL })
		}
		return hs
	}

	submit := func() {
		if busy.Get() {
			return
		}
		var upgradeFn func(context.Context, matrix.RegisterRequest) error
		if a.upgradeGuestFn != nil {
			upgradeFn = a.upgradeGuestFn
		} else if a.matrix != nil {
			upgradeFn = a.matrix.UpgradeGuest
		}
		if upgradeFn == nil {
			return
		}

		pass := password.Get()
		stage := prompt.Get()
		var auth *matrix.RegisterUIAuth
		if stage == nil {
			if pass == "" {
				errText.Set(locales.RegisterErrEnterCredentials(cx))
				return
			}
			if pass != confirmPassword.Get() {
				errText.Set(locales.GuestUpgradePasswordMismatch(cx))
				return
			}
		} else {
			if stage.NextStage == matrix.AuthTypeRegistrationToken && strings.TrimSpace(token.Get()) == "" {
				errText.Set(locales.ErrRegisterTokenRequired(cx))
				return
			}
			auth = stage.Answer(token.Get())
		}

		stopReq()
		ctx, cancel := context.WithCancel(context.Background())
		cancelMu.Lock()
		cancelReq = cancel
		cancelMu.Unlock()
		attempt++
		n := attempt
		busy.Set(true)
		errText.Set("")

		req := matrix.RegisterRequest{
			Password: pass,
			Auth:     auth,
		}
		go func() {
			defer cancel()
			err := upgradeFn(ctx, req)
			cx.Post(func() {
				if n != attempt {
					return
				}
				busy.Set(false)
				var need *matrix.RegisterUIARequiredError
				if errors.As(err, &need) && need != nil {
					prompt.Set(need)
					if need.NextStage != matrix.AuthTypeRegistrationToken {
						token.Set("")
					}
					if need.Rejected {
						if need.ErrorMsg != "" {
							errText.Set(need.ErrorMsg)
						} else {
							errText.Set(locales.RegisterStageRejected(cx))
						}
					} else {
						errText.Set("")
					}
					return
				}
				if err != nil {
					if errors.Is(err, context.Canceled) {
						return
					}
					var weak *uia.WeakPasswordError
					if errors.Is(err, matrix.ErrUsernameInUse) ||
						errors.Is(err, matrix.ErrUsernameInvalid) ||
						errors.Is(err, matrix.ErrUsernameExclusive) ||
						errors.As(err, &weak) {
						prompt.Set(nil)
						token.Set("")
					}
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.guestUpgradeOpen.Set(false)
				reset()
				a.showToast(locales.GuestUpgradeSuccess(cx))
			})
		}()
	}

	secondary := func() core.Style {
		return core.Style{FontSize: uiPt(13), LineHeight: uiPt(19), Color: a.roles().TextSecondary}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.guestUpgradeOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		OnBack: func() bool {
			if prompt.GetUntracked() == nil {
				return false
			}
			if !busy.GetUntracked() {
				prompt.Set(nil)
				token.Set("")
				errText.Set("")
			}
			return true
		},
		TitleFunc: func() string { return locales.GuestUpgradeTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						stage := prompt.Get()
						if stage == nil {
							return core.View{
								Style: core.Style{Gap: uiPt(12)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.GuestUpgradeSubtitle(cx, string(a.ownUserID())) },
										StyleFunc:   secondary,
									},
									a.adwBoxedList(cx,
										withTestID(
											a.adwEntryRowFunc(cx, func() string { return locales.LoginPassword(cx) }, nil, password, true, submit),
											"guest-upgrade-password",
										),
										withTestID(
											a.adwEntryRowFunc(cx, func() string { return locales.GuestUpgradeConfirmPassword(cx) }, nil, confirmPassword, true, submit),
											"guest-upgrade-confirm",
										),
									),
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: uiPt(8)},
										Children: []core.Node{
											withTestID(
												a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
												"guest-upgrade-cancel",
											),
											withTestID(
												a.adwCompactButtonBusy(cx, func() string { return locales.GuestUpgradeAction(cx) }, adwButtonSuggested, nil, busy.Get, submit),
												"guest-upgrade-submit",
											),
										},
									},
								},
							}
						}

						var descFn, actionFn func() string
						var stageBody core.Node
						switch stage.NextStage {
						case matrix.AuthTypeRegistrationToken:
							descFn = func() string { return locales.RegisterTokenDesc(cx, serverName()) }
							actionFn = func() string { return locales.CommonContinue(cx) }
							stageBody = a.adwBoxedList(cx,
								withTestID(
									a.adwEntryRowFunc(cx, func() string { return locales.RegisterTokenLabel(cx) }, nil, token, false, submit),
									"guest-upgrade-token",
								),
							)
						case matrix.AuthTypeTerms:
							descFn = func() string { return locales.RegisterTermsDesc(cx, serverName()) }
							actionFn = func() string { return locales.RegisterTermsAgree(cx) }
							if len(stage.Policies) > 0 {
								rows := make([]core.Node, 0, len(stage.Policies))
								for _, pol := range stage.Policies {
									policy := pol
									rows = append(rows, a.adwActionRowFunc(
										cx,
										func() string {
											doc := policy.DocFor(i18n.Language(cx))
											if doc.Name != "" {
												return doc.Name
											}
											return policy.ID
										},
										func() string { return policy.DocFor(i18n.Language(cx)).URL },
										a.adwExternalLinkIcon(),
										func() {
											if u := policy.DocFor(i18n.Language(cx)).URL; u != "" {
												cx.OpenURL(u, nil)
											}
										},
									))
								}
								stageBody = a.adwBoxedList(cx, rows...)
							}
						default:
							descFn = func() string { return locales.RegisterBrowserStageDesc(cx, serverName()) }
							actionFn = func() string { return locales.CommonContinue(cx) }
							fallbackURL := stage.FallbackURL
							stageBody = a.adwBoxedList(cx,
								withTestID(
									a.adwActionRowFunc(
										cx,
										func() string { return locales.RegisterOpenVerification(cx) },
										func() string { return locales.RegisterOpenVerificationDesc(cx) },
										a.adwExternalLinkIcon(),
										func() {
											if fallbackURL != "" {
												cx.OpenURL(fallbackURL, nil)
											}
										},
									),
									"guest-upgrade-open-fallback",
								),
							)
						}

						children := []core.Node{
							core.Text{ContentFunc: descFn, StyleFunc: secondary},
						}
						if stage.StageCount > 1 && stage.StageIndex > 0 {
							step, total := strconv.Itoa(stage.StageIndex), strconv.Itoa(stage.StageCount)
							children = append(children, core.Text{
								ContentFunc: func() string { return locales.RegisterStepProgress(cx, step, total) },
								StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted} },
							})
						}
						if stageBody != nil {
							children = append(children, stageBody)
						}
						children = append(children, core.View{
							Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: uiPt(8)},
							Children: []core.Node{
								a.adwCompactButton(cx, func() string { return locales.CommonBack(cx) }, adwButtonRegular, func() {
									if busy.Get() {
										return
									}
									prompt.Set(nil)
									token.Set("")
									errText.Set("")
								}),
								withTestID(
									a.adwCompactButtonBusy(cx, actionFn, adwButtonSuggested, nil, busy.Get, submit),
									"guest-upgrade-continue",
								),
							},
						})
						return core.View{Style: core.Style{Gap: uiPt(12)}, Children: children}
					}),
					a.inlineError(errText),
				},
			},
		},
	})
}
