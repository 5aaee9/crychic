// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"crychic/internal/theme"
)

// verificationMemo tracks the active store's interactive verification.
func (a *App) verificationMemo(cx *core.Scope) *core.Memo[state.Verification] {
	return core.NewMemoFunc(cx, func() state.Verification {
		return readAccount(a, func(st *state.Store) state.Verification { return st.Verification })
	}, state.Verification.Equal)
}

func (a *App) verificationMemoFor(cx *core.Scope, storeFn func() *state.Store) *core.Memo[state.Verification] {
	return core.NewMemoFunc(cx, func() state.Verification {
		a.observeAccountState()
		st := storeFn()
		if st == nil {
			return state.Verification{}
		}
		var v state.Verification
		st.WithRLock(func(s *state.Store) { v = s.Verification })
		return v
	}, state.Verification.Equal)
}

// verificationPanel shows the steps of the active verification. dismissLabel
// names the button that closes a cancelled verification; headingSize controls
// the step title scale (24pt on the full-window login page, 18pt inside the
// workspace dialog); errMsg receives action errors.
func (a *App) verificationPanel(cx *core.Scope, verification *core.Memo[state.Verification], dismissLabel func() string, headingSize core.Points, errMsg *core.Signal[string]) core.Node {
	return a.verificationPanelFor(cx, func() *matrix.Service { return a.matrix }, verification, dismissLabel, headingSize, errMsg)
}

func (a *App) verificationPanelFor(cx *core.Scope, svcFn func() *matrix.Service, verification *core.Memo[state.Verification], dismissLabel func() string, headingSize core.Points, errMsg *core.Signal[string]) core.Node {
	busy := core.NewSignal(cx, false)
	run := func(fn func(ctx context.Context, svc *matrix.Service) error) {
		svc := svcFn()
		if busy.Get() || svc == nil {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := fn(context.Background(), svc)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
				}
			})
		}()
	}
	cancel := func(mismatch bool) func() {
		return func() {
			run(func(ctx context.Context, svc *matrix.Service) error {
				return svc.Trust().CancelVerification(ctx, mismatch)
			})
		}
	}
	dismiss := func() {
		if svc := svcFn(); svc != nil {
			svc.Trust().DismissVerification()
		}
	}
	otherDevice := func() string {
		v := verification.Get()
		switch {
		case v.DeviceName != "":
			return v.DeviceName
		case v.DeviceID != "":
			return string(v.DeviceID)
		}
		return locales.VerifyOtherDeviceFallback(cx)
	}
	userName := func() string {
		svc, v := svcFn(), verification.Get()
		if svc == nil {
			return string(v.UserID)
		}
		return svc.VerificationPeerName(v)
	}
	// perPeer picks the text for verifying another user or an own device.
	perPeer := func(cx *core.Scope, user, device func(*core.Scope, string) string) func() string {
		return func() string {
			if verification.Get().UserID != "" {
				return user(cx, userName())
			}
			return device(cx, otherDevice())
		}
	}
	waitingTitle := func(cx *core.Scope) func() string {
		return func() string {
			if verification.Get().UserID != "" {
				return locales.VerifyUserWaitingTitle(cx, userName())
			}
			return locales.VerifyWaitingTitle(cx)
		}
	}
	phase := core.NewMemo(cx, func() state.VerificationPhase { return verification.Get().Phase })
	canScan := func() bool { return verification.Get().ScanAvailable && cx.Env().CanScanCode() }
	scan := func() {
		a.scanVerificationCode(cx, func(data []byte) {
			run(func(ctx context.Context, svc *matrix.Service) error { return svc.Trust().ScanQRCode(ctx, data) })
		})
	}
	emojiInstead := func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return verification.Get().EmojiAvailable }, Then: func(cx *core.Scope) core.Node {
			return a.adwCompactButton(cx, func() string { return locales.VerifyCompareEmojiInstead(cx) }, adwButtonRegular, func() {
				run(func(ctx context.Context, svc *matrix.Service) error { return svc.Trust().StartEmojiVerification(ctx) })
			})
		}}
	}

	showPhase := func(p state.VerificationPhase, step func(*core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return phase.Get() == p }, Then: step}
	}
	return core.Group{
		showPhase(state.VerificationIncoming, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyRequestTitle(cx) }, headingSize,
				perPeer(cx, locales.VerifyUserRequestDesc, locales.VerifyRequestDesc),
				nil,
				a.adwPillButton(cx, func() string { return locales.VerifyAccept(cx) }, adwButtonSuggested, func() {
					run(func(ctx context.Context, svc *matrix.Service) error { return svc.Trust().AcceptVerification(ctx) })
				}),
				a.adwCompactButton(cx, func() string { return locales.VerifyDecline(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationWaiting, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, waitingTitle(cx), headingSize,
				func() string {
					v := verification.Get()
					if v.UserID != "" {
						if v.DeviceID == "" {
							return locales.VerifyUserWaitingDesc(cx)
						}
						return locales.VerifyUserPreparingDesc(cx)
					}
					if v.DeviceID == "" && !v.Incoming {
						return locales.VerifyWaitingAnyDesc(cx)
					}
					return locales.VerifyWaitingDeviceDesc(cx, otherDevice())
				},
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationShowQR, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyScanTitle(cx) }, headingSize,
				perPeer(cx, locales.VerifyUserScanDesc, locales.VerifyScanDesc),
				core.Each(
					func() [][]byte { return [][]byte{verification.Get().QRCode} },
					func(data []byte) string { return string(data) },
					func(cx *core.Scope, data func() []byte, _ func() int) core.Node {
						return a.qrCodeView(cx, core.Untracked(cx, data), func() string { return locales.VerifyQRLabel(cx) }, uiPt(240), nil)
					},
				),
				core.Show{When: canScan, Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.VerifyScanOtherTitle(cx) }, adwButtonRegular, scan)
				}},
				emojiInstead(cx),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationScanQR, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyScanOtherTitle(cx) }, headingSize,
				perPeer(cx, locales.VerifyUserScanOtherDesc, locales.VerifyScanOtherDesc),
				nil,
				core.Show{When: canScan, Then: func(cx *core.Scope) core.Node {
					return a.adwPillButton(cx, func() string { return locales.VerifyScanCode(cx) }, adwButtonSuggested, scan)
				}},
				emojiInstead(cx),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationScanned, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, waitingTitle(cx), headingSize,
				perPeer(cx, locales.VerifyUserScannedDesc, locales.VerifyScannedDesc),
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationConfirmScan, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyConfirmScanTitle(cx) }, headingSize,
				perPeer(cx, locales.VerifyUserConfirmScanDesc, locales.VerifyConfirmScanDesc),
				nil,
				a.adwPillButton(cx, func() string { return locales.CommonYes(cx) }, adwButtonSuggested, func() {
					run(func(ctx context.Context, svc *matrix.Service) error { return svc.Trust().ConfirmQRScan(ctx) })
				}),
				a.adwCompactButton(cx, func() string { return locales.CommonNo(cx) }, adwButtonFlat, cancel(true)),
			)
		}),
		showPhase(state.VerificationCompare, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyCompareTitle(cx) }, headingSize,
				func() string {
					if len(verification.Get().Emojis) == 0 {
						return perPeer(cx, locales.VerifyUserCompareNumbersDesc, locales.VerifyCompareNumbersDesc)()
					}
					return perPeer(cx, locales.VerifyUserCompareEmojiDesc, locales.VerifyCompareEmojiDesc)()
				},
				a.sasView(cx, verification),
				a.adwPillButton(cx, func() string { return locales.VerifyTheyMatch(cx) }, adwButtonSuggested, func() {
					run(func(ctx context.Context, svc *matrix.Service) error { return svc.Trust().ConfirmVerification(ctx) })
				}),
				a.adwCompactButton(cx, func() string { return locales.VerifyTheyDontMatch(cx) }, adwButtonFlat, cancel(true)),
			)
		}),
		showPhase(state.VerificationConfirmed, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, waitingTitle(cx), headingSize,
				perPeer(cx, locales.VerifyUserConfirmMatchDesc, locales.VerifyConfirmMatchDesc),
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		}),
		showPhase(state.VerificationFinishing, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyGettingKeysTitle(cx) }, headingSize,
				func() string {
					if verification.Get().DeviceID == "" {
						return locales.VerifyGettingKeysAnyDesc(cx)
					}
					return locales.VerifyGettingKeysDeviceDesc(cx, otherDevice())
				},
				a.verificationSpinner(),
			)
		}),
		showPhase(state.VerificationCancelled, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyCancelledTitle(cx) }, headingSize,
				func() string { return formatVerificationCancelReason(locales.For(cx), verification.Get().CancelKind) },
				nil,
				a.adwPillButton(cx, dismissLabel, adwButtonRegular, dismiss),
			)
		}),
		showPhase(state.VerificationVerified, func(cx *core.Scope) core.Node {
			return a.verificationStep(cx, func() string { return locales.VerifyUserDoneTitle(cx) }, headingSize,
				func() string { return locales.VerifyUserDoneDesc(cx, userName()) },
				nil,
				a.adwPillButton(cx, dismissLabel, adwButtonSuggested, dismiss),
			)
		}),
	}
}

// verificationStep lays out one verification step: heading, optional body and
// centered actions.
func (a *App) verificationStep(cx *core.Scope, title func() string, headingSize core.Points, description func() string, body core.Node, actions ...core.Node) core.Node {
	children := []core.Node{a.pageHeadingSized(title, headingSize, description)}
	if body != nil {
		children = append(children, body)
	}
	if len(actions) > 0 {
		children = append(children, core.View{
			Style:    core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8)},
			Children: actions,
		})
	}
	return core.View{Style: core.Style{Gap: uiPt(20)}, Children: children}
}

func (a *App) pageHeadingSized(title func() string, titleSize core.Points, description func() string) core.Node {
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(6)},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				Style:       core.Style{FontSize: titleSize, FontWeight: core.FontWeightBold, Color: theme.ColorText, TextAlign: core.TextAlignCenter},
			},
			core.Text{
				ContentFunc: description,
				Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorTextMuted, TextAlign: core.TextAlignCenter},
			},
		},
	}
}

func (a *App) verificationSpinner() core.Node {
	return core.View{
		Style: core.Style{Height: core.Pt(uiPt(48)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			nsui.Spinner{Size: uiPt(32), LineWidth: uiPt(3), Tint: func() core.Color { return a.roles().Accent }},
		},
	}
}

// sasView shows the short authentication string: emoji with their names, or
// three numbers when the other device does not support emoji.
func (a *App) sasView(cx *core.Scope, verification *core.Memo[state.Verification]) core.Node {
	type position struct {
		index int
		emoji bool
	}
	type sasCell struct {
		slot              position
		text, description string
	}
	cells := core.NewMemoFunc(cx, func() []sasCell {
		v := verification.Get()
		if len(v.Emojis) > 0 {
			out := make([]sasCell, len(v.Emojis))
			for i, e := range v.Emojis {
				out[i] = sasCell{slot: position{index: i, emoji: true}, text: e.Emoji, description: e.Description}
			}
			return out
		}
		out := make([]sasCell, len(v.Decimals))
		for i, d := range v.Decimals {
			out[i] = sasCell{slot: position{index: i}, text: strconv.Itoa(d)}
		}
		return out
	}, slices.Equal)
	cell := func(cx *core.Scope, item func() sasCell, _ func() int) core.Node {
		text := func() string { return item().text }
		if !core.Untracked(cx, item).slot.emoji {
			return core.Text{
				ContentFunc: text,
				StyleFunc: func() core.Style {
					return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(28), FontWeight: core.FontWeightBold, Color: theme.ColorText}
				},
			}
		}
		return core.View{
			Style: core.Style{Width: core.Pt(uiPt(76)), AlignItems: core.AlignCenter, Gap: uiPt(4)},
			Children: []core.Node{
				core.Text{ContentFunc: text, Style: core.Style{FontSize: uiPt(36)}},
				core.Text{
					ContentFunc: func() string { return formatSASEmojiName(locales.For(cx), item().description) },
					MaxLines:    2,
					Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted, TextAlign: core.TextAlignCenter},
				},
			},
		}
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			JustifyContent: core.JustifyCenter,
			Gap:            uiPt(12),
		},
		Children: []core.Node{core.Each(cells.Get, func(c sasCell) position { return c.slot }, cell)},
	}
}

// verifyMode is the way the user chose to verify an unverified device.
type verifyMode int

const (
	verifyChoose verifyMode = iota
	verifyRecoveryKey
	verifyReset
)

// verifyDeviceStep is the login step for a signed-in but unverified device.
func (a *App) verifyDeviceStep(
	cx *core.Scope,
	verification *core.Memo[state.Verification],
	mode *core.Signal[verifyMode],
	recoveryKey *core.Signal[string],
	busy, resetBusy *core.Signal[bool],
	errMsg *core.Signal[string],
	submitRecoveryKey, chooseVerification func(),
) core.Node {
	type encryptionState struct{ checked, crossSigning, recoveryKey bool }
	enc := core.NewMemo(cx, func() encryptionState {
		a.observeAccountState()
		st := a.authStore()
		if st == nil {
			return encryptionState{}
		}
		var e encryptionState
		st.WithRLock(func(s *state.Store) {
			e = encryptionState{s.Account.VerificationChecked, s.Account.HasCrossSigning, s.Account.HasSSSS}
		})
		return e
	})
	startSelfVerification := func() {
		svc := a.authService()
		if busy.Get() || svc == nil {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := svc.Trust().StartSelfVerification(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
				}
			})
		}()
	}
	isAdding := func() bool { return a.addingAccount != nil && a.addingAccount.Get() }
	exitLabel := func() string {
		if isAdding() {
			return locales.CommonCancel(cx)
		}
		return locales.CommonLogOut(cx)
	}
	logOut := func() { a.logOut(cx, nil) }
	chevron := func(spinning func() bool) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(uiPt(24)), Height: core.Pt(uiPt(24)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				core.Show{
					When: spinning,
					Then: func(cx *core.Scope) core.Node {
						return nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG:   lucide.ChevronRight(),
							Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSubtle},
						}
					},
				},
			},
		}
	}

	setup := func(cx *core.Scope) core.Node {
		return a.recoverySetupPanel(cx, recoverySetupSpec{
			Intro: recoveryIntro{
				Title:       func() string { return locales.RecoverySetUpTitle(cx) },
				Description: func() string { return locales.RecoverySetUpDesc(cx) },
				Action:      func() string { return locales.RecoverySetUpAction(cx) },
			},
			NewPlan:     a.authResetEncryptionPlan,
			HeadingSize: uiPt(24),
			ErrMsg:      errMsg,
			CancelLabel: exitLabel,
			OnCancel:    logOut,
		})
	}
	reset := func(cx *core.Scope) core.Node {
		return a.recoverySetupPanel(cx, recoverySetupSpec{
			Intro: recoveryIntro{
				Title:       func() string { return locales.RecoveryResetTitle(cx) },
				Description: func() string { return locales.RecoveryResetDesc(cx) },
				Action:      func() string { return locales.RecoveryResetAction(cx) },
				Destructive: true,
			},
			NewPlan:     a.authResetEncryptionPlan,
			HeadingSize: uiPt(24),
			ErrMsg:      errMsg,
			CancelLabel: func() string { return locales.CommonCancel(cx) },
			Busy:        resetBusy,
			OnCancel:    chooseVerification,
		})
	}
	enterRecoveryKey := func(cx *core.Scope) core.Node {
		return a.verificationStep(cx, func() string { return locales.VerifyEnterRecoveryTitle(cx) }, uiPt(24),
			func() string { return locales.VerifyEnterRecoveryDesc(cx) },
			a.adwBoxedList(cx,
				a.adwEntryRowFunc(cx, func() string { return locales.VerifyRecoveryKeyLabel(cx) }, func() string { return "EsT..." }, recoveryKey, false, submitRecoveryKey),
			),
			a.adwPillButtonBusy(cx, func() string { return locales.VerifyAction(cx) }, adwButtonSuggested, busy.Get, submitRecoveryKey),
		)
	}
	choose := func(cx *core.Scope) core.Node {
		devices := core.View{Children: []core.Node{
			a.adwActionRowFunc(cx, func() string { return locales.VerifyUseAnotherDevice(cx) },
				func() string { return locales.VerifyUseAnotherDeviceDesc(cx) },
				chevron(busy.Get), startSelfVerification),
			core.Show{
				When: func() bool { return enc.Get().recoveryKey },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						a.adwHairline(),
						a.adwActionRowFunc(cx, func() string { return locales.VerifyUseRecoveryKey(cx) },
							func() string { return locales.VerifyUseRecoveryKeyDesc(cx) },
							chevron(func() bool { return false }), func() {
								errMsg.Set("")
								mode.Set(verifyRecoveryKey)
							}),
					}
				},
			},
		}}
		resetRow := a.adwActionRowFunc(cx, func() string { return locales.VerifyResetEncryption(cx) },
			func() string { return locales.VerifyResetEncryptionDesc(cx) },
			chevron(func() bool { return false }), func() {
				errMsg.Set("")
				mode.Set(verifyReset)
			})
		return a.verificationStep(cx, func() string { return locales.VerifyThisDeviceTitle(cx) }, uiPt(24),
			func() string { return locales.VerifyThisDeviceDesc(cx) },
			a.adwBoxedList(cx, devices, resetRow),
			a.adwCompactButtonBusy(cx, exitLabel, adwButtonFlat, nil, a.loggingOut.Get, logOut),
		)
	}
	selectMode := func(cx *core.Scope) core.Node {
		return core.Group{
			core.Show{When: func() bool { return mode.Get() == verifyChoose }, Then: choose},
			core.Show{When: func() bool { return mode.Get() == verifyRecoveryKey }, Then: enterRecoveryKey},
			core.Show{When: func() bool { return mode.Get() == verifyReset }, Then: reset},
		}
	}

	return core.Show{
		When: func() bool { return verification.Get().Phase != state.VerificationIdle },
		Then: func(cx *core.Scope) core.Node {
			return a.verificationPanelFor(cx, a.authService, verification, func() string { return locales.CommonBack(cx) }, uiPt(24), errMsg)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return enc.Get().checked },
				Then: func(cx *core.Scope) core.Node {
					return core.Show{When: func() bool { return enc.Get().crossSigning }, Then: selectMode, Else: setup}
				},
				Else: func(*core.Scope) core.Node { return a.verificationSpinner() },
			}
		},
	}
}

// verificationRequestRow adds a button to the timeline row of a verification
// request while this user can still answer it.
func (a *App) verificationRequestRow(cx *core.Scope, row core.View, eventID id.EventID) core.View {
	canAnswer := core.NewMemo(cx, func() bool {
		a.observeService()
		return a.matrix != nil && a.matrix.Trust().CanAnswerRequest(eventID)
	})
	row.Style.Direction = core.Row
	row.Style.Gap = uiPt(8)
	row.Style.MinHeight = core.Pt(uiPt(40))
	row.Children = append(row.Children, core.Show{
		When: canAnswer.Get,
		Then: func(cx *core.Scope) core.Node {
			return a.adwCompactButton(cx, func() string { return locales.VerifyUserRespond(cx) }, adwButtonRegular, func() {
				svc := a.matrix
				go func() {
					if err := svc.Trust().OpenRequest(context.Background(), eventID); err != nil {
						cx.Post(func() { a.showErrorToast(err, formatMatrixError(locales.For(cx), err)) })
					}
				}()
			})
		},
	})
	return row
}

func (a *App) verificationDialogOpen() bool {
	return readAccount(a, func(st *state.Store) bool {
		return loggedInAndVerified(st) && st.Verification.Phase != state.VerificationIdle
	})
}

// verificationDialog shows verifications while the workspace is open, such as
// requests from the user's other devices or from other users.
func (a *App) verificationDialog(cx *core.Scope, onClosed func()) core.Node {
	verification := a.verificationMemo(cx)
	errMsg := core.NewSignal(cx, "")
	return a.adwPopup(cx, adwPopupSpec{
		Open:     a.verificationDialogOpen,
		OnClosed: onClosed,
		OnOpenChange: func(open bool, _ base.Reason) {
			if open || a.matrix == nil {
				return
			}
			errMsg.Set("")
			if verification.GetUntracked().Active() {
				go a.matrix.Trust().CancelVerification(context.Background(), false)
				return
			}
			a.matrix.Trust().DismissVerification()
		},
		TitleFunc: func() string {
			if verification.Get().UserID != "" {
				return locales.VerifyUserDialogTitle(cx)
			}
			return locales.VerifyDialogTitle(cx)
		},
		Width: uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(24), Right: uiPt(24), Top: uiPt(20), Bottom: uiPt(12)}, Gap: uiPt(12)},
				Children: []core.Node{
					a.verificationPanel(cx, verification, func() string { return locales.CommonClose(cx) }, uiPt(18), errMsg),
					a.inlineError(errMsg),
				},
			},
		},
	})
}
