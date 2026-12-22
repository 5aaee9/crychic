// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
)

const defaultRegisterAvailDebounce = 350 * time.Millisecond

// loginAuthService is what the login and registration wizard needs from the backend.
type loginAuthService interface {
	DiscoverAndGetFlows(ctx context.Context, raw string) (*matrix.LoginInfo, error)
	Login(ctx context.Context, homeserver, username, password string) error
	LoginBrowser(ctx context.Context, info *matrix.LoginInfo, copyFn func(acceptLang string) matrix.AuthCallbackCopy, openURL func(string)) error
	LoginDeviceCode(ctx context.Context, info *matrix.LoginInfo, onCode func(matrix.DeviceCode)) error
	LoginWithToken(ctx context.Context, info *matrix.LoginInfo, token string) error
	RegisterBrowser(ctx context.Context, info *matrix.LoginInfo, copyFn func(acceptLang string) matrix.AuthCallbackCopy, openURL func(string)) error
	CheckUsernameAvailable(ctx context.Context, homeserverURL, username string) error
	Register(ctx context.Context, req matrix.RegisterRequest) error
	RegisterGuest(ctx context.Context, homeserverURL string) error
	Verify(ctx context.Context, recoveryKey string) error
}

func (a *App) loginAuthService() loginAuthService {
	if a.loginAuthOverride != nil {
		return a.loginAuthOverride
	}
	if svc := a.authService(); svc != nil {
		return svc
	}
	return nil
}

func (a *App) usernameCheckDebounce() time.Duration {
	if a.registerAvailDebounce > 0 {
		return a.registerAvailDebounce
	}
	return defaultRegisterAvailDebounce
}

type usernameAvailStatus uint8

const (
	usernameAvailIdle usernameAvailStatus = iota
	usernameAvailChecking
	usernameAvailOK
	usernameAvailBad
)

type registerController struct {
	cx           *core.Scope
	app          *App
	loginInfo    *core.Signal[*matrix.LoginInfo]
	registerMode *core.Signal[bool]
	busy         *core.Signal[bool]
	errMsg       *core.Signal[string]

	username        *core.Signal[string]
	password        *core.Signal[string]
	confirmPassword *core.Signal[string]
	token           *core.Signal[string]
	uia             *core.Signal[*matrix.RegisterUIARequiredError]

	availStatus *core.Signal[usernameAvailStatus]
	availErr    *core.Signal[string]
	availShown  bool

	attempt   int
	regCancel context.CancelFunc

	availMu     sync.Mutex
	availSeq    int
	availTimer  *time.Timer
	availCancel context.CancelFunc
}

func newRegisterController(
	cx *core.Scope,
	app *App,
	loginInfo *core.Signal[*matrix.LoginInfo],
	registerMode *core.Signal[bool],
	busy *core.Signal[bool],
	errMsg *core.Signal[string],
) *registerController {
	rc := &registerController{
		cx:              cx,
		app:             app,
		loginInfo:       loginInfo,
		registerMode:    registerMode,
		busy:            busy,
		errMsg:          errMsg,
		username:        core.NewSignal(cx, ""),
		password:        core.NewSignal(cx, ""),
		confirmPassword: core.NewSignal(cx, ""),
		token:           core.NewSignal(cx, ""),
		uia:             core.NewSignal[*matrix.RegisterUIARequiredError](cx, nil),
		availStatus:     core.NewSignal(cx, usernameAvailIdle),
		availErr:        core.NewSignal(cx, ""),
	}
	cx.Cleanup(func() {
		rc.cancelAvailCheck()
		rc.cancelRegister()
	})

	// Debounce username availability checks while editing in traditional
	// registration mode.
	cx.Effect(func() {
		active := registerMode.Get()
		info := loginInfo.Get()
		stage := rc.uia.Get()
		user := strings.TrimSpace(rc.username.Get())
		cx.Untrack(func() {
			rc.scheduleAvailCheck(active, info, stage, user)
		})
	})

	return rc
}

func (rc *registerController) cancelAvailCheck() {
	rc.availMu.Lock()
	rc.availSeq++
	if rc.availTimer != nil {
		rc.availTimer.Stop()
		rc.availTimer = nil
	}
	if rc.availCancel != nil {
		rc.availCancel()
		rc.availCancel = nil
	}
	rc.availMu.Unlock()
}

func (rc *registerController) clearAvailErrorIfShown() {
	if rc.availShown && rc.errMsg.GetUntracked() == rc.availErr.GetUntracked() {
		rc.errMsg.Set("")
	}
	rc.availShown = false
}

func (rc *registerController) scheduleAvailCheck(active bool, info *matrix.LoginInfo, stage *matrix.RegisterUIARequiredError, user string) {
	rc.cancelAvailCheck()
	if !active || info == nil || !info.SupportsRegister || stage != nil || user == "" {
		rc.clearAvailErrorIfShown()
		rc.availStatus.Set(usernameAvailIdle)
		rc.availErr.Set("")
		return
	}
	svc := rc.app.loginAuthService()
	if svc == nil {
		return
	}
	rc.clearAvailErrorIfShown()
	rc.availStatus.Set(usernameAvailIdle)
	rc.availErr.Set("")

	hsURL := info.HomeserverURL
	rc.availMu.Lock()
	seq := rc.availSeq
	rc.availTimer = time.AfterFunc(rc.app.usernameCheckDebounce(), func() {
		rc.cx.Post(func() {
			rc.availMu.Lock()
			if seq != rc.availSeq {
				rc.availMu.Unlock()
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			rc.availCancel = cancel
			rc.availMu.Unlock()

			rc.availStatus.Set(usernameAvailChecking)
			go func() {
				defer cancel()
				err := svc.CheckUsernameAvailable(ctx, hsURL, user)
				rc.cx.Post(func() {
					rc.availMu.Lock()
					stale := seq != rc.availSeq
					rc.availMu.Unlock()
					if stale || errors.Is(err, context.Canceled) {
						return
					}
					if err == nil {
						rc.clearAvailErrorIfShown()
						rc.availStatus.Set(usernameAvailOK)
						rc.availErr.Set("")
						return
					}
					if errors.Is(err, matrix.ErrUsernameInUse) || errors.Is(err, matrix.ErrUsernameInvalid) || errors.Is(err, matrix.ErrUsernameExclusive) {
						msg := rc.app.inlineMatrixError(locales.For(rc.cx), err)
						rc.availStatus.Set(usernameAvailBad)
						rc.availErr.Set(msg)
						rc.errMsg.Set(msg)
						rc.availShown = true
						return
					}
					// Transient errors or rate limits do not block submitting the form.
					rc.availStatus.Set(usernameAvailIdle)
					rc.availErr.Set("")
				})
			}()
		})
	})
	rc.availMu.Unlock()
}

func (rc *registerController) open(prefillUser string) {
	rc.reset()
	if prefillUser != "" {
		rc.username.Set(prefillUser)
	}
}

func (rc *registerController) cancelRegister() {
	if rc.regCancel != nil {
		rc.regCancel()
		rc.regCancel = nil
	}
}

func (rc *registerController) leaveStage() {
	rc.cancelRegister()
	rc.attempt++
	rc.busy.Set(false)
	rc.uia.Set(nil)
	rc.token.Set("")
	rc.errMsg.Set("")
}

func (rc *registerController) reset() {
	rc.cancelRegister()
	rc.attempt++
	rc.busy.Set(false)
	rc.cancelAvailCheck()
	rc.clearAvailErrorIfShown()
	rc.username.Set("")
	rc.password.Set("")
	rc.confirmPassword.Set("")
	rc.token.Set("")
	rc.uia.Set(nil)
	rc.availStatus.Set(usernameAvailIdle)
	rc.availErr.Set("")
}

func (rc *registerController) submit(isWaiting func() bool) {
	info := rc.loginInfo.Get()
	svc := rc.app.loginAuthService()
	if info == nil || !info.SupportsRegister || rc.busy.Get() || isWaiting() || svc == nil {
		return
	}

	user := strings.TrimSpace(rc.username.Get())
	pass := rc.password.Get()
	confirm := rc.confirmPassword.Get()
	stage := rc.uia.Get()

	var auth *matrix.RegisterUIAuth
	if stage == nil {
		if user == "" || pass == "" {
			rc.errMsg.Set(locales.RegisterErrEnterCredentials(rc.cx))
			return
		}
		if pass != confirm {
			rc.errMsg.Set(locales.AccountPasswordMismatch(rc.cx))
			return
		}
		if rc.availStatus.Get() == usernameAvailBad {
			if msg := rc.availErr.Get(); msg != "" {
				rc.errMsg.Set(msg)
				rc.availShown = true
				return
			}
		}
	} else {
		if stage.NextStage == matrix.AuthTypeRegistrationToken && strings.TrimSpace(rc.token.Get()) == "" {
			rc.errMsg.Set(locales.ErrRegisterTokenRequired(rc.cx))
			return
		}
		auth = stage.Answer(rc.token.Get())
	}

	rc.cancelAvailCheck()
	rc.cancelRegister()
	ctx, cancel := context.WithCancel(context.Background())
	rc.regCancel = cancel
	rc.attempt++
	attempt := rc.attempt
	rc.busy.Set(true)
	rc.availShown = false
	rc.errMsg.Set("")

	req := matrix.RegisterRequest{
		HomeserverURL: info.HomeserverURL,
		Username:      user,
		Password:      pass,
		Auth:          auth,
	}
	go func() {
		defer cancel()
		err := svc.Register(ctx, req)
		rc.cx.Post(func() {
			if attempt != rc.attempt {
				return
			}
			rc.regCancel = nil
			rc.busy.Set(false)

			var need *matrix.RegisterUIARequiredError
			if errors.As(err, &need) && need != nil {
				rc.uia.Set(need)
				if need.NextStage != matrix.AuthTypeRegistrationToken {
					rc.token.Set("")
				}
				if need.Rejected {
					if need.ErrorMsg != "" {
						rc.errMsg.Set(need.ErrorMsg)
					} else {
						rc.errMsg.Set(locales.RegisterStageRejected(rc.cx))
					}
				} else {
					rc.errMsg.Set("")
				}
				return
			}
			if err != nil {
				var weak *uia.WeakPasswordError
				if errors.Is(err, matrix.ErrUsernameInUse) ||
					errors.Is(err, matrix.ErrUsernameInvalid) ||
					errors.Is(err, matrix.ErrUsernameExclusive) ||
					errors.As(err, &weak) {
					rc.uia.Set(nil)
					rc.token.Set("")
				}
				rc.errMsg.Set(rc.app.inlineMatrixError(locales.For(rc.cx), err))
				return
			}

			rc.reset()
			if rc.app.prefsStore != nil {
				rc.app.prefsStore.Update(func(p *config.Preferences) {
					p.LastHomeserver = info.HomeserverURL
				})
			}
			rc.app.showToast(locales.RegisterAccountCreated(rc.cx))
		})
	}()
}

func (a *App) registerStepView(
	cx *core.Scope,
	info *matrix.LoginInfo,
	rc *registerController,
	waitingBrowser *core.Signal[bool],
	isWaiting func() bool,
	stopLoginWait func(),
	doBrowserRegister func(),
	onBackToLogin func(),
) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if stage := rc.uia.Get(); stage != nil {
			return a.registerUIAView(cx, info, rc, stage, isWaiting)
		}

		submit := func() { rc.submit(isWaiting) }

		var children []core.Node
		children = append(children, core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(6)},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.RegisterCreateAccountOn(cx, info.ServerName) },
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(24),
							FontWeight: core.FontWeightBold,
							Color:      a.roles().Text,
							TextAlign:  core.TextAlignCenter,
						}
					},
				},
				core.Text{
					Content: info.HomeserverURL,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize: uiPt(12.5),
							Color:    a.roles().TextMuted,
						}
					},
				},
			},
		})

		if info.SupportsOAuthRegister {
			methods := []core.Node{
				withTestID(
					a.loginMethodButton(
						func() string { return locales.RegisterContinueInBrowser(cx) },
						func() string { return locales.LoginWaitingForBrowser(cx) },
						waitingBrowser.Get,
						adwButtonSuggested,
						doBrowserRegister,
					),
					"register-browser-button",
				),
				// Fixed-height slot for Cancel so the button never shifts layout.
				core.View{
					Style: core.Style{
						Height:         core.Pt(uiPt(34)),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Show{
							When: isWaiting,
							Then: func(cx *core.Scope) core.Node {
								return a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, stopLoginWait)
							},
						},
					},
				},
			}
			children = append(children, core.View{
				Style:    core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
				Children: methods,
			})
		}

		if info.SupportsOAuthRegister && info.SupportsRegister {
			children = append(children, core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(12),
				},
				Children: []core.Node{
					core.View{StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.roles().Hairline}
					}},
					core.Text{
						ContentFunc: func() string { return locales.CommonOr(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12), Color: a.roles().TextSubtle}
						},
					},
					core.View{StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.roles().Hairline}
					}},
				},
			})
		}

		if info.SupportsRegister {
			btnKind := adwButtonSuggested
			if info.SupportsOAuthRegister {
				btnKind = adwButtonRegular
			}
			children = append(children,
				a.adwBoxedList(cx,
					withTestID(
						a.adwEntryRowWithSuffixFunc(
							cx,
							func() string { return locales.LoginUsername(cx) },
							func() string { return "alice" },
							rc.username,
							false,
							submit,
							a.registerUsernameSuffix(cx, rc),
						),
						"register-username",
					),
					withTestID(
						a.adwEntryRowFunc(cx, func() string { return locales.LoginPassword(cx) }, nil, rc.password, true, submit),
						"register-password",
					),
					withTestID(
						a.adwEntryRowFunc(cx, func() string { return locales.AccountConfirmPassword(cx) }, nil, rc.confirmPassword, true, submit),
						"register-confirm-password",
					),
				),
				core.View{
					Style: core.Style{AlignItems: core.AlignCenter},
					Children: []core.Node{
						withTestID(
							a.adwPillButtonBusy(cx, func() string { return locales.LoginCreateAccount(cx) }, btnKind, rc.busy.Get, submit),
							"register-submit",
						),
					},
				},
			)
		}

		children = append(children, core.View{
			Style: core.Style{AlignItems: core.AlignCenter},
			Children: []core.Node{
				withTestID(
					a.adwCompactButton(cx, func() string { return locales.LoginLogInInstead(cx) }, adwButtonFlat, onBackToLogin),
					"register-back-to-login",
				),
			},
		})

		return core.View{
			Style:    core.Style{Gap: uiPt(18)},
			Children: children,
		}
	})
}

func (a *App) registerUsernameSuffix(cx *core.Scope, rc *registerController) core.Node {
	// Fixed 24x24 container keeps the entry width stable across status transitions.
	return core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(24)),
			Height:         core.Pt(uiPt(24)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch rc.availStatus.Get() {
				case usernameAvailChecking:
					return core.View{
						Tooltip: a.tooltipFunc(func() string { return locales.RegisterCheckingUsername(cx) }),
						Children: []core.Node{
							nsui.Spinner{
								Size:      uiPt(16),
								LineWidth: uiPt(2),
								Tint:      func() core.Color { return a.roles().Accent },
							},
						},
					}
				case usernameAvailOK:
					return core.View{
						TestID:  "register-username-available",
						Tooltip: a.tooltipFunc(func() string { return locales.RegisterUsernameAvailable(cx) }),
						Children: []core.Node{
							core.Icon{
								SVG: lucide.Check(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16), Color: a.roles().Success}
								},
							},
						},
					}
				case usernameAvailBad:
					return core.View{
						TestID:  "register-username-unavailable",
						Tooltip: a.tooltipFunc(rc.availErr.Get),
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CircleAlert(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16), Color: a.roles().Danger}
								},
							},
						},
					}
				default:
					return core.View{}
				}
			}),
		},
	}
}

func (a *App) registerUIAView(
	cx *core.Scope,
	info *matrix.LoginInfo,
	rc *registerController,
	stage *matrix.RegisterUIARequiredError,
	isWaiting func() bool,
) core.Node {
	submit := func() { rc.submit(isWaiting) }

	var titleFn, descFn, actionFn func() string
	var body core.Node
	switch stage.NextStage {
	case matrix.AuthTypeRegistrationToken:
		titleFn = func() string { return locales.RegisterTokenTitle(cx) }
		descFn = func() string { return locales.RegisterTokenDesc(cx, info.ServerName) }
		actionFn = func() string { return locales.CommonContinue(cx) }
		body = a.adwBoxedList(cx,
			withTestID(
				a.adwEntryRowFunc(cx, func() string { return locales.RegisterTokenLabel(cx) }, nil, rc.token, false, submit),
				"register-token-entry",
			),
		)
	case matrix.AuthTypeTerms:
		titleFn = func() string { return locales.RegisterTermsTitle(cx) }
		descFn = func() string { return locales.RegisterTermsDesc(cx, info.ServerName) }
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
			body = a.adwBoxedList(cx, rows...)
		}
	default:
		titleFn = func() string { return locales.RegisterBrowserStageTitle(cx) }
		descFn = func() string { return locales.RegisterBrowserStageDesc(cx, info.ServerName) }
		actionFn = func() string { return locales.CommonContinue(cx) }
		fallbackURL := stage.FallbackURL
		body = a.adwBoxedList(cx,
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
				"register-open-fallback",
			),
		)
	}

	headerChildren := []core.Node{
		core.Text{
			ContentFunc: titleFn,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize:   uiPt(24),
					FontWeight: core.FontWeightBold,
					Color:      a.roles().Text,
					TextAlign:  core.TextAlignCenter,
				}
			},
		},
		core.Text{
			ContentFunc: descFn,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize:   uiPt(13.5),
					LineHeight: uiPt(20),
					Color:      a.roles().TextMuted,
					TextAlign:  core.TextAlignCenter,
				}
			},
		},
	}
	if stage.StageCount > 1 && stage.StageIndex > 0 {
		step, total := strconv.Itoa(stage.StageIndex), strconv.Itoa(stage.StageCount)
		headerChildren = append(headerChildren, core.Text{
			ContentFunc: func() string { return locales.RegisterStepProgress(cx, step, total) },
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: uiPt(12),
					Color:    a.roles().TextSubtle,
				}
			},
		})
	}

	children := []core.Node{
		core.View{
			Style:    core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
			Children: headerChildren,
		},
	}
	if body != nil {
		children = append(children, body)
	}
	children = append(children, core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
		Children: []core.Node{
			withTestID(
				a.adwPillButtonBusy(cx, actionFn, adwButtonSuggested, rc.busy.Get, submit),
				"register-uia-submit",
			),
			withTestID(
				a.adwCompactButton(cx, func() string { return locales.CommonBack(cx) }, adwButtonFlat, rc.leaveStage),
				"register-uia-back",
			),
		},
	})

	return core.View{
		Style:    core.Style{Gap: uiPt(18)},
		Children: children,
	}
}
