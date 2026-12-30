// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"crychic/internal/theme"
)

type presetHomeserver struct {
	Domain      string
	Description func(*core.Scope) string
}

var commonHomeservers = []presetHomeserver{
	{Domain: "matrix.org", Description: locales.LoginPresetMatrixOrg},
	{Domain: "mozilla.org", Description: locales.LoginPresetMozilla},
	{Domain: "catgirl.cloud", Description: locales.LoginPresetCatgirlCloud},
	{Domain: "unredacted.org", Description: locales.LoginPresetUnredactedOrg},
}

var loginEasterEggs = map[string]func(*core.Scope) string{
	"wechat.com":          locales.LoginEasterEggWeChat,
	"qq.com":              locales.LoginEasterEggQQ,
	"t.me":                locales.LoginEasterEggTelegram,
	"discord.com":         locales.LoginEasterEggDiscord,
	"signal.org":          locales.LoginEasterEggSignal,
	"whatsapp.com":        locales.LoginEasterEggWhatsApp,
	"slack.com":           locales.LoginEasterEggSlack,
	"teams.microsoft.com": locales.LoginEasterEggTeams,
}

type homeserverEntry struct {
	*core.Signal[string]
	seen map[string]bool
	egg  *core.Signal[func(*core.Scope) string]
}

func (entry *homeserverEntry) Set(raw string) {
	previous := entry.GetUntracked()
	entry.Signal.Set(raw)
	domain := strings.ToLower(strings.TrimSpace(raw))
	title := loginEasterEggs[domain]
	if title == nil && entry.egg.GetUntracked() == nil {
		return
	}
	if strings.EqualFold(domain, strings.TrimSpace(previous)) {
		return
	}
	if title != nil && !entry.seen[domain] {
		entry.seen[domain] = true
		switch len(entry.seen) {
		case 3:
			title = locales.LoginEasterEggHaruhikage
		case 5:
			title = locales.LoginEasterEggLifetime
		}
	}
	entry.egg.Set(title)
}

func (entry *homeserverEntry) hasEasterEgg() bool { return entry.egg.Get() != nil }

func (entry *homeserverEntry) heading(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pct(100), Height: core.Pt(uiPt(32)), JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if title := entry.egg.Get(); title != nil {
						return title(cx)
					}
					return locales.LoginChooseHomeserver(cx)
				},
				MaxLines:             1,
				AdjustsFontSizeToFit: true,
				MinimumFontScale:     0.6,
				Style: core.Style{
					FontSize:   uiPt(24),
					FontWeight: core.FontWeightBold,
					Color:      theme.ColorText,
					TextAlign:  core.TextAlignCenter,
				},
			},
		},
	}
}

func (a *App) httpLoginWarning(cx *core.Scope, target string, cancel, connect func()) core.Node {
	return core.View{
		Style: core.Style{Gap: uiPt(12)},
		Children: []core.Node{
			a.adwStatusPageFunc(cx, lucide.LockOpen, func() string { return locales.LoginHTTPTitle(cx) }, func() string {
				return target + "\n\n" + locales.LoginHTTPWarning(cx)
			}),
			a.adwPillButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, cancel),
			a.adwPillButton(cx, func() string { return locales.LoginHTTPConnect(cx) }, adwButtonDestructive, connect),
		},
	}
}

func (a *App) loginView(cx *core.Scope) core.Node {
	customServer := &homeserverEntry{
		Signal: core.NewSignal(cx, ""),
		seen:   make(map[string]bool),
		egg:    core.NewSignalFunc[func(*core.Scope) string](cx, nil, nil),
	}
	loginInfo := core.NewSignal[*matrix.LoginInfo](cx, nil)

	username := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	recoveryKey := core.NewSignal(cx, "")
	verifyBy := core.NewSignal(cx, verifyChoose)
	verification := a.verificationMemoFor(cx, a.authStore)

	checkingTarget := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	waitingBrowser := core.NewSignal(cx, false)
	waitingDevice := core.NewSignal(cx, false)
	deviceCode := core.NewSignal[*matrix.DeviceCode](cx, nil)
	registerMode := core.NewSignal(cx, false)
	tokenMode := core.NewSignal(cx, false)
	loginCode := core.NewSignal(cx, "")
	errMsg := core.NewSignal(cx, "")
	reg := newRegisterController(cx, a, loginInfo, registerMode, busy, errMsg)

	// An added account authenticates through its own pending session.
	loginService := func() (loginAuthService, func() bool) {
		svc := a.loginAuthService()
		if a.loginAuthOverride != nil {
			return svc, a.sameMatrix(a.matrix)
		}
		return svc, func() bool { return a.authService() == svc }
	}

	pendingHTTP := core.NewSignal(cx, "")
	discover := func(slotKey, target string) {
		svc, current := loginService()
		if busy.Get() || svc == nil {
			return
		}
		if target == "" {
			errMsg.Set(locales.LoginErrEnterHomeserver(cx))
			return
		}
		checkingTarget.Set(slotKey)
		errMsg.Set("")
		runScopedOpResult(cx, scopedOpResultOptions[*matrix.LoginInfo]{
			Busy:            busy,
			Timeout:         15 * time.Second,
			CancelOnDispose: true,
			Guard:           current,
			Finally:         func() { checkingTarget.Set("") },
			Work: func(ctx context.Context) (*matrix.LoginInfo, error) {
				return svc.DiscoverAndGetFlows(ctx, target)
			},
			OnDone: func(info *matrix.LoginInfo, err error) {
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				if info == nil {
					return
				}
				registerMode.Set(false)
				tokenMode.Set(false)
				loginCode.Set("")
				reg.reset()
				loginInfo.Set(info)
				if info.PrefillUser != "" {
					username.Set(info.PrefillUser)
				}
				password.Set("")
				errMsg.Set("")
			},
		})
	}

	checkServer := func(slotKey, target string) {
		target = strings.TrimSpace(target)
		if !busy.Get() && matrix.NeedsHTTPConfirmation(target) {
			errMsg.Set("")
			pendingHTTP.Set(target)
			return
		}
		discover(slotKey, target)
	}

	submitCustomServer := func() {
		if !customServer.hasEasterEgg() {
			checkServer("__custom__", customServer.Get())
		}
	}

	showError := func(err error) { errMsg.Set(a.inlineMatrixError(locales.For(cx), err)) }
	signedIn := func(info *matrix.LoginInfo, message string) {
		if info != nil && a.prefsStore != nil {
			a.prefsStore.Update(func(p *config.Preferences) {
				p.LastHomeserver = info.HomeserverURL
			})
		}
		a.showToast(message)
	}
	loginWait := newScopedOp(cx)
	isWaiting := func() bool { return waitingBrowser.Get() || waitingDevice.Get() }
	stopLoginWait := func() {
		loginWait.Cancel()
		waitingBrowser.Set(false)
		waitingDevice.Set(false)
		deviceCode.Set(nil)
	}
	startLoginWait := func(
		waiting *core.Signal[bool], current func() bool, login func(context.Context) error,
		success func(*core.Scope) string, onError func(error),
	) {
		info := loginInfo.Get()
		waiting.Set(true)
		errMsg.Set("")
		loginWait.Start(0, login, func(err error) {
			stopLoginWait()
			if !current() || errors.Is(err, context.Canceled) {
				return
			}
			if err != nil {
				onError(err)
				return
			}
			signedIn(info, success(cx))
		})
	}

	doBrowserLogin := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || busy.Get() || isWaiting() || svc == nil {
			return
		}
		lang, browser := i18n.Language(cx), a.authBrowser(cx)
		startLoginWait(waitingBrowser, current, func(ctx context.Context) error {
			return svc.LoginBrowser(ctx, info, func(acceptLang string) matrix.AuthCallbackCopy {
				return authCallbackCopyFor(lang, acceptLang)
			}, browser)
		}, locales.LoginSignedIn, showError)
	}

	doBrowserRegister := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || !info.SupportsOAuthRegister || busy.Get() || isWaiting() || svc == nil {
			return
		}
		lang, browser := i18n.Language(cx), a.authBrowser(cx)
		startLoginWait(waitingBrowser, current, func(ctx context.Context) error {
			return svc.RegisterBrowser(ctx, info, func(acceptLang string) matrix.AuthCallbackCopy {
				return authCallbackCopyFor(lang, acceptLang)
			}, browser)
		}, locales.RegisterAccountCreated, showError)
	}

	doDeviceLogin := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || busy.Get() || isWaiting() || svc == nil {
			return
		}
		startLoginWait(waitingDevice, current, func(ctx context.Context) error {
			return svc.LoginDeviceCode(ctx, info, func(code matrix.DeviceCode) {
				cx.Post(func() {
					if ctx.Err() == nil && current() {
						deviceCode.Set(&code)
					}
				})
			})
		}, locales.LoginSignedIn, func(err error) {
			switch {
			case errors.Is(err, matrix.ErrDeviceCodeExpired):
				errMsg.Set(locales.LoginDeviceCodeExpired(cx))
			case errors.Is(err, matrix.ErrDeviceCodeDenied):
				errMsg.Set(locales.LoginDeviceCodeDenied(cx))
			default:
				showError(err)
			}
		})
	}

	runAuth := func(current func() bool, work func(context.Context) error, onSuccess func()) {
		errMsg.Set("")
		runScopedOp(cx, scopedOpOptions{
			Busy:  busy,
			Guard: current,
			Work:  work,
			OnDone: func(err error) {
				if err != nil {
					showError(err)
					return
				}
				onSuccess()
			},
		})
	}
	doPasswordLogin := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || busy.Get() || isWaiting() || svc == nil {
			return
		}
		user := username.Get()
		pass := password.Get()
		if user == "" || pass == "" {
			errMsg.Set(locales.LoginErrEnterCredentials(cx))
			return
		}
		runAuth(current, func(ctx context.Context) error {
			return svc.Login(ctx, info.HomeserverURL, user, pass)
		}, func() { signedIn(info, locales.LoginSignedIn(cx)) })
	}

	doGuestLogin := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || busy.Get() || isWaiting() || svc == nil {
			return
		}
		runAuth(current, func(ctx context.Context) error {
			return svc.RegisterGuest(ctx, info.HomeserverURL)
		}, func() { signedIn(info, locales.LoginGuestSignedIn(cx)) })
	}

	doTokenLogin := func() {
		info := loginInfo.Get()
		svc, current := loginService()
		if info == nil || busy.Get() || isWaiting() || svc == nil {
			return
		}
		code := strings.TrimSpace(loginCode.Get())
		if code == "" {
			errMsg.Set(locales.ErrLoginTokenEmpty(cx))
			return
		}
		runAuth(current, func(ctx context.Context) error {
			return svc.LoginWithToken(ctx, info, code)
		}, func() { signedIn(info, locales.LoginSignedIn(cx)) })
	}

	doVerify := func() {
		svc, current := loginService()
		if busy.Get() || svc == nil {
			return
		}
		key := recoveryKey.Get()
		if key == "" {
			errMsg.Set(locales.LoginErrEnterRecoveryKey(cx))
			return
		}
		runAuth(current, func(ctx context.Context) error {
			return svc.Verify(ctx, key)
		}, func() { a.showToast(locales.LoginDeviceVerified(cx)) })
	}

	openedForAdd := a.addingAccount != nil && a.addingAccount.GetUntracked()
	isAdding := func() bool {
		return openedForAdd || (a.addingAccount != nil && a.addingAccount.Get())
	}

	isVerifying := func() bool {
		a.observeAccountState()
		if a.loginSessionErr.Get() != nil {
			return false
		}
		st := a.authStore()
		if st == nil {
			return false
		}
		var loggedIn bool
		st.WithRLock(func(s *state.Store) { loggedIn = s.Account.LoggedIn })
		return loggedIn
	}

	goBack := func() bool {
		if isVerifying() {
			if verifyBy.GetUntracked() == verifyRecoveryKey && verification.GetUntracked().Phase == state.VerificationIdle {
				errMsg.Set("")
				verifyBy.Set(verifyChoose)
				return true
			}
			if isAdding() {
				errMsg.Set("")
				stopLoginWait()
				a.cancelAddAccount(nil)
				return true
			}
			return false
		}
		if registerMode.GetUntracked() {
			errMsg.Set("")
			if reg.uia.GetUntracked() != nil {
				reg.leaveStage()
				return true
			}
			stopLoginWait()
			reg.reset()
			registerMode.Set(false)
			return true
		}
		if info := loginInfo.GetUntracked(); info != nil && tokenMode.GetUntracked() && !info.LoginTokenOnly() {
			tokenMode.Set(false)
			loginCode.Set("")
			errMsg.Set("")
			return true
		}
		if loginInfo.GetUntracked() != nil {
			errMsg.Set("")
			stopLoginWait()
			reg.reset()
			tokenMode.Set(false)
			loginCode.Set("")
			loginInfo.Set(nil)
			return true
		}
		if isAdding() {
			errMsg.Set("")
			stopLoginWait()
			a.cancelAddAccount(nil)
			return true
		}
		return false
	}

	hasInnerStep := func() bool {
		return registerMode.GetUntracked() || loginInfo.GetUntracked() != nil
	}
	cx.OnBackPressWith(func() bool {
		if openedForAdd && (a.addingAccount == nil || !a.addingAccount.GetUntracked()) {
			return false
		}
		if cx.Env().KeyboardHeight() > 0 {
			cx.DismissKeyboard()
			return true
		}
		return goBack()
	}, core.BackOptions{
		Takes: func() bool {
			if openedForAdd && (a.addingAccount == nil || !a.addingAccount.GetUntracked()) {
				return false
			}
			return cx.Env().KeyboardHeight() > 0 || hasInnerStep()
		},
	})

	canGoBack := func() bool {
		if isAdding() {
			return true
		}
		if isVerifying() {
			return verifyBy.Get() == verifyRecoveryKey && verification.Get().Phase == state.VerificationIdle
		}
		return loginInfo.Get() != nil
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Position:   core.Relative,
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Direction:  core.Column,
				Overflow:   core.Hidden,
				PaddingEnv: core.EnvAll(core.EnvSafeArea),
				Background: a.roles().View,
			}
		},
		Children: []core.Node{
			setupBackdrop(a.roles),
			a.barBack(
				// The page stays while it slides out, but no longer leads anywhere.
				func() bool { return canGoBack() && (!openedForAdd || a.addingAccount.Get()) },
				func() string { return locales.CommonBack(cx) },
				func() { goBack() }),

			// Flat AdwHeaderBar: Back button aligned at (8, 8), theme toggle on the right
			core.View{
				StyleFunc: func() core.Style {
					pad := edgesXY(uiPt(headerBackInset), 0)
					if a.verticalBar.holdsBack() {
						pad.Left = uiPt(16)
					}
					return core.Style{
						Height:         core.Pt(uiPt(headerBarHeight)),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        pad,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return canGoBack() && !a.verticalBar.holdsBack() },
								Then: func(cx *core.Scope) core.Node {
									return withTestID(
										a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, func() {
											goBack()
										}),
										"login-back-button",
									)
								},
							},
							core.Show{
								When: isAdding,
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return locales.LoginAddAccountTitle(cx) },
										Style:       core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightSemibold, Color: theme.ColorText},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
						Children: []core.Node{
							withTestID(
								a.adwIconButtonFunc(cx, lucide.Globe, func() string { return locales.LoginProxyAction(cx) }, nil, func() {
									target := customServer.GetUntracked()
									if info := loginInfo.GetUntracked(); info != nil && info.HomeserverURL != "" {
										target = info.HomeserverURL
									}
									a.openLoginProxy(target)
								}),
								"login-proxy-button",
							),
							a.adwIconButtonFunc(cx, lucide.SunMoon, func() string { return locales.ThemeSwitchAction(cx) }, nil, func() {
								a.toggleTheme(cx)
							}),
						},
					},
				},
			},

			// Centered AdwClamp directly on window canvas
			core.Scroll{
				TestID: "login-body",
				Style: core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
					MarginEnv: core.EnvEdges{Bottom: core.EnvKeyboard},
				},
				Children: []core.Node{core.View{
					Style: core.Style{
						MinHeight:      core.Pct(100),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Padding:        core.Edges{Left: uiPt(24), Right: uiPt(24), Bottom: uiPt(46)},
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Width:    core.Pct(100),
								MaxWidth: core.Pt(uiPt(380)),
								Gap:      uiPt(20),
							},
							Children: []core.Node{
								// Step 3: Verify device
								core.Show{
									When: isVerifying,
									Then: func(cx *core.Scope) core.Node {
										return a.verifyDeviceStep(cx, verification, verifyBy, recoveryKey, busy, errMsg, doVerify)
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool { return loginInfo.Get() == nil || a.loginSessionErr.Get() != nil },
											// Step 1: Homeserver introduction page
											Then: func(cx *core.Scope) core.Node {
												rows := make([]core.Node, 0, len(commonHomeservers)+1)
												for _, hs := range commonHomeservers {
													preset := hs
													rows = append(rows, a.adwActionRow(
														cx,
														preset.Domain,
														func() string { return preset.Description(cx) },
														core.View{
															Style: core.Style{
																Width:          core.Pt(uiPt(24)),
																Height:         core.Pt(uiPt(24)),
																AlignItems:     core.AlignCenter,
																JustifyContent: core.JustifyCenter,
															},
															Children: []core.Node{
																core.Show{
																	When: func() bool { return checkingTarget.Get() == preset.Domain },
																	Then: func(cx *core.Scope) core.Node {
																		return nsui.Spinner{
																			Size:      uiPt(16),
																			LineWidth: uiPt(2),
																			Tint:      func() core.Color { return a.roles().Accent },
																		}
																	},
																	Else: func(cx *core.Scope) core.Node {
																		return core.Icon{
																			SVG:   lucide.ChevronRight(),
																			Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSubtle},
																		}
																	},
																},
															},
														},
														func() { checkServer(preset.Domain, preset.Domain) },
													))
												}

												// Last row: Custom homeserver entry with in-place spinner
												rows = append(rows, a.adwEntryRowWithSuffixFunc(
													cx,
													func() string { return locales.LoginCustomHomeserver(cx) },
													func() string { return "example.org" },
													customServer,
													false,
													submitCustomServer,
													core.View{
														Style: core.Style{
															Width:          core.Pt(uiPt(32)),
															Height:         core.Pt(uiPt(32)),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.Dynamic(func(cx *core.Scope) core.Node {
																if checkingTarget.Get() == "__custom__" {
																	return nsui.Spinner{
																		Size:      uiPt(16),
																		LineWidth: uiPt(2),
																		Tint:      func() core.Color { return a.roles().Accent },
																	}
																}
																if customServer.hasEasterEgg() {
																	return core.Icon{SVG: lucide.Music(), Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSubtle}}
																}
																return a.adwIconButtonFunc(cx, lucide.ArrowRight, func() string { return locales.CommonContinue(cx) }, nil, submitCustomServer)
															}),
														},
													},
												))

												picker := core.View{
													Style: core.Style{Gap: uiPt(20)},
													Children: []core.Node{
														core.View{
															Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(10)},
															Children: []core.Node{
																customServer.heading(cx),
																// Structural Matrix ID visual: @user : [ example.org ]
																core.View{
																	Style: core.Style{
																		Direction:    core.Row,
																		AlignItems:   core.AlignCenter,
																		Gap:          uiPt(2),
																		Padding:      core.Edges{Left: uiPt(12), Right: uiPt(6), Top: uiPt(5), Bottom: uiPt(5)},
																		CornerRadius: uiPt(999),
																		Background:   theme.ColorCard,
																		BorderWidth:  1,
																		BorderColor:  theme.ColorHairline,
																	},
																	Children: []core.Node{
																		core.Text{
																			Content: "@user",
																			StyleFunc: func() core.Style {
																				return core.Style{
																					FontFamily: a.effectiveMonoFontFamily(),
																					FontSize:   uiPt(13),
																					Color:      a.roles().TextSubtle,
																				}
																			},
																		},
																		core.Text{
																			Content: ":",
																			StyleFunc: func() core.Style {
																				return core.Style{
																					FontFamily: a.effectiveMonoFontFamily(),
																					FontSize:   uiPt(13),
																					Color:      a.roles().TextFaint,
																					Margin:     edgesXY(uiPt(2), 0),
																				}
																			},
																		},
																		core.View{
																			Style: core.Style{
																				Padding:      edgesXY(uiPt(9), uiPt(2)),
																				CornerRadius: uiPt(999),
																				Background:   theme.ColorActive,
																			},
																			Children: []core.Node{
																				core.Text{
																					ContentFunc: func() string {
																						if s := customServer.Get(); s != "" {
																							return s
																						}
																						return "example.org"
																					},
																					StyleFunc: func() core.Style {
																						return core.Style{
																							FontFamily: a.effectiveMonoFontFamily(),
																							FontSize:   uiPt(13),
																							FontWeight: core.FontWeightSemibold,
																							Color:      a.roles().Text,
																						}
																					},
																				},
																			},
																		},
																	},
																},
															},
														},
														a.adwBoxedList(cx, rows...),
													},
												}
												return core.Show{
													When: func() bool { return pendingHTTP.Get() != "" && a.loginSessionErr.Get() == nil },
													Then: func(cx *core.Scope) core.Node {
														return a.httpLoginWarning(cx, pendingHTTP.Get(), func() { pendingHTTP.Set("") }, func() {
															target := pendingHTTP.Get()
															pendingHTTP.Set("")
															discover("__custom__", target)
														})
													},
													Else: func(*core.Scope) core.Node {
														return core.Show{
															When: func() bool { return a.loginSessionErr.Get() != nil },
															Then: a.loginUnavailableView,
															Else: func(*core.Scope) core.Node { return picker },
														}
													},
												}
											},
											// Step 2: Authentication methods detected from the server
											Else: func(cx *core.Scope) core.Node {
												return core.Dynamic(func(cx *core.Scope) core.Node {
													info := loginInfo.Get()
													if info == nil {
														return core.View{}
													}
													if code := deviceCode.Get(); code != nil {
														return a.deviceCodeStep(cx, *code, stopLoginWait)
													}
													if registerMode.Get() {
														return a.registerStepView(cx, info, reg, waitingBrowser, isWaiting, stopLoginWait, doBrowserRegister, func() {
															stopLoginWait()
															reg.reset()
															errMsg.Set("")
															registerMode.Set(false)
														})
													}

													var children []core.Node
													children = append(children, core.View{
														Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(6)},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.LoginLogInTo(cx, info.ServerName) },
																Style: core.Style{
																	FontSize:   uiPt(24),
																	FontWeight: core.FontWeightBold,
																	Color:      theme.ColorText,
																},
															},
															core.Text{
																Content: info.HomeserverURL,
																Style: core.Style{
																	FontSize: uiPt(12.5),
																	Color:    theme.ColorTextMuted,
																},
															},
														},
													})

													if tokenMode.Get() || info.LoginTokenOnly() {
														children = append(children, a.loginTokenEntry(cx, loginCode, busy.Get, doTokenLogin))
														return core.View{
															Style:    core.Style{Gap: uiPt(18)},
															Children: children,
														}
													}

													if info.SupportsBrowser() {
														methods := []core.Node{
															a.loginMethodButton(func() string { return locales.LoginContinueInBrowser(cx) }, func() string { return locales.LoginWaitingForBrowser(cx) }, waitingBrowser.Get, adwButtonSuggested, doBrowserLogin),
														}
														if info.SupportsDeviceCode {
															methods = append(methods, a.loginMethodButton(func() string { return locales.LoginWithAnotherDevice(cx) }, func() string { return locales.LoginRequestingCode(cx) }, waitingDevice.Get, adwButtonRegular, doDeviceLogin))
														}
														// Fixed-height slot for Cancel so the buttons never shift layout
														methods = append(methods, core.View{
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
														})
														children = append(children, core.View{
															Style:    core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
															Children: methods,
														})
													}

													if info.SupportsBrowser() && info.SupportsPassword {
														children = append(children, core.View{
															Style: core.Style{
																Direction:  core.Row,
																AlignItems: core.AlignCenter,
																Gap:        uiPt(12),
															},
															Children: []core.Node{
																core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1), Background: theme.ColorHairline}},
																core.Text{
																	ContentFunc: func() string { return locales.CommonOr(cx) },
																	Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextSubtle},
																},
																core.View{Style: core.Style{FlexGrow: 1, Height: core.Pt(1), Background: theme.ColorHairline}},
															},
														})
													}

													if info.SupportsPassword {
														btnKind := adwButtonSuggested
														if info.SupportsBrowser() {
															btnKind = adwButtonRegular
														}
														children = append(children,
															a.adwBoxedList(cx,
																a.adwEntryRowFunc(cx, func() string { return locales.LoginUsername(cx) }, func() string { return "alice" }, username, false, doPasswordLogin),
																a.adwEntryRowFunc(cx, func() string { return locales.LoginPassword(cx) }, nil, password, true, doPasswordLogin),
															),
															core.View{
																Style: core.Style{AlignItems: core.AlignCenter},
																Children: []core.Node{
																	a.adwPillButtonBusy(cx, func() string { return locales.LoginLogIn(cx) }, btnKind, busy.Get, doPasswordLogin),
																},
															},
														)
													}

													if info.SupportsLoginToken {
														children = append(children, core.View{
															Style: core.Style{AlignItems: core.AlignCenter},
															Children: []core.Node{
																withTestID(
																	a.adwCompactButton(cx, func() string { return locales.LoginUseToken(cx) }, adwButtonFlat, func() {
																		stopLoginWait()
																		errMsg.Set("")
																		tokenMode.Set(true)
																	}),
																	"login-use-token",
																),
															},
														})
													}

													if info.SupportsRegistration() {
														children = append(children, core.View{
															Style: core.Style{AlignItems: core.AlignCenter},
															Children: []core.Node{
																withTestID(
																	a.adwCompactButton(cx, func() string { return locales.LoginCreateAccount(cx) }, adwButtonFlat, func() {
																		stopLoginWait()
																		reg.open(info.PrefillUser)
																		errMsg.Set("")
																		registerMode.Set(true)
																	}),
																	"login-create-account",
																),
															},
														})
													}

													children = append(children, core.View{
														Style: core.Style{AlignItems: core.AlignCenter},
														Children: []core.Node{
															withTestID(
																a.adwCompactButton(cx, func() string { return locales.LoginContinueAsGuest(cx) }, adwButtonFlat, doGuestLogin),
																"login-continue-guest",
															),
														},
													})

													return core.View{
														Style:    core.Style{Gap: uiPt(18)},
														Children: children,
													}
												})
											},
										}
									},
								},

								a.inlineError(errMsg),
							},
						},
					},
				}},
			},
		},
	}
}

// loginMethodButton is a pill button that shows an in-place spinner and a
// waiting label while its login method runs.
func (a *App) loginMethodButton(label, waitingLabel func() string, waiting func() bool, kind adwButtonKind, onPress func()) core.Node {
	foreground := func() core.Color {
		if kind == adwButtonSuggested {
			return a.roles().OnAccent
		}
		return a.roles().Text
	}
	return core.View{
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Height:         core.Pt(uiPt(38)),
				MinWidth:       core.Pt(uiPt(240)),
				Padding:        edgesXY(uiPt(22), 0),
				CornerRadius:   uiPt(999),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            uiPt(8),
			}
			if kind == adwButtonSuggested {
				st.Background = p.Accent
				st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
			} else {
				st.Background = p.Fill
				st.Hover = &core.Style{Background: p.FillStrong}
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: waiting,
				Then: func(cx *core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: foreground}
				},
			},
			core.Text{
				ContentFunc: func() string {
					if waiting() {
						return waitingLabel()
					}
					return label()
				},
				StyleFunc: func() core.Style {
					return core.Style{Color: foreground(), FontSize: uiPt(14), FontWeight: core.FontWeightBold}
				},
			},
		},
	}
}

func authCallbackCopyFor(lang, acceptLang string) matrix.AuthCallbackCopy {
	candidate := strings.TrimSpace(lang)
	if candidate == "" {
		candidate = strings.TrimSpace(acceptLang)
	}
	matched := locales.Catalog.Match(candidate)
	if matched == "" {
		matched = locales.Source
	}
	msgs := locales.In(matched)
	return matrix.AuthCallbackCopy{
		Lang:          matched,
		SignedInTitle: msgs.AuthCallbackSignedInTitle(),
		FailedTitle:   msgs.AuthCallbackFailedTitle(),
		Success:       msgs.AuthCallbackSuccess(),
		Cancelled:     msgs.AuthCallbackCancelled,
		StateMismatch: msgs.AuthCallbackStateMismatch(),
		MissingCode:   msgs.AuthCallbackMissingCode(),
		MissingToken:  msgs.AuthCallbackMissingToken(),
	}
}
