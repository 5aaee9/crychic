// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"crychic/internal/matrix/trust"
	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

const recoveryKeyFileName = "recovery-key.txt"

// recoveryPlan gives the account a recovery key in one way: by resetting
// encryption, or by storing this device's keys under a new key. The setup
// panel shows Key and runs Apply, and knows nothing else about either.
type recoveryPlan struct {
	Key   string
	Apply func(ctx context.Context, auth *uia.Auth) error
}

func (a *App) resetEncryptionPlan() (*recoveryPlan, error) {
	return a.resetEncryptionPlanFor(func() *matrix.Service { return a.matrix })
}

func (a *App) authResetEncryptionPlan() (*recoveryPlan, error) {
	return a.resetEncryptionPlanFor(a.authService)
}

func (a *App) resetEncryptionPlanFor(svcFn func() *matrix.Service) (*recoveryPlan, error) {
	r, err := trust.NewEncryptionReset()
	if err != nil {
		return nil, err
	}
	return &recoveryPlan{
		Key: r.Key.String(),
		Apply: func(ctx context.Context, auth *uia.Auth) error {
			return a.resetEncryptionFor(ctx, svcFn(), r, auth)
		},
	}, nil
}

func (a *App) resetEncryptionFor(ctx context.Context, svc *matrix.Service, r *trust.EncryptionReset, auth *uia.Auth) error {
	if a.resetEncryptionFn != nil {
		return a.resetEncryptionFn(ctx, r, auth)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.Trust().ResetEncryption(ctx, r, auth)
}

func (a *App) changeRecoveryKeyPlan() (*recoveryPlan, error) {
	key, err := trust.NewRecoveryKey()
	if err != nil {
		return nil, err
	}
	return &recoveryPlan{
		Key: key.String(),
		// Storing secrets this device already holds needs no authentication.
		Apply: func(ctx context.Context, _ *uia.Auth) error {
			return a.changeRecoveryKey(ctx, key)
		},
	}, nil
}

func (a *App) changeRecoveryKey(ctx context.Context, key *trust.RecoveryKey) error {
	if a.changeRecoveryKeyFn != nil {
		return a.changeRecoveryKeyFn(ctx, key)
	}
	if a.matrix == nil {
		return mxerr.ErrClientUnavailable
	}
	return a.matrix.Trust().ChangeRecoveryKey(ctx, key)
}

// canChangeRecoveryKey reports whether this device holds every secret a new
// recovery key protects, so it can change the key without a reset.
func (a *App) canChangeRecoveryKey() bool {
	if a.canChangeRecoveryKeyFn != nil {
		return a.canChangeRecoveryKeyFn()
	}
	return a.matrix != nil && a.matrix.Trust().CanChangeRecoveryKey()
}

// recoveryIntro is the first step of the setup panel, which says what the
// user is about to do.
type recoveryIntro struct {
	Title, Description, Action func() string
	Destructive                bool
}

type recoverySetupSpec struct {
	Intro   recoveryIntro
	NewPlan func() (*recoveryPlan, error)
	// HeadingSize is the step title scale: 24pt on the login page, 18pt in
	// a dialog.
	HeadingSize core.Points
	ErrMsg      *core.Signal[string]
	// Busy is true while the panel applies its plan, so a host can keep
	// itself open. Nil keeps it to the panel.
	Busy *core.Signal[bool]
	// CancelLabel names the button that leaves the panel. Nil shows none.
	CancelLabel func() string
	OnCancel    func()
	OnDone      func()
}

type recoveryStep int

const (
	recoveryStepIntro recoveryStep = iota
	recoveryStepKey
	recoveryStepApply
)

// recoverySetupPanel walks the user through creating a recovery key: what
// will happen, the key to save, then applying it with any authentication
// the server asks for.
func (a *App) recoverySetupPanel(cx *core.Scope, spec recoverySetupSpec) core.Node {
	step := core.NewSignal(cx, recoveryStepIntro)
	plan := core.NewSignal[*recoveryPlan](cx, nil)
	busy := spec.Busy
	if busy == nil {
		busy = core.NewSignal(cx, false)
	}
	prompt := newUIAPrompt(cx)
	errMsg := spec.ErrMsg
	showErr := func(err error) { errMsg.Set(a.inlineMatrixError(locales.For(cx), err)) }

	begin := func() {
		p, err := spec.NewPlan()
		if err != nil {
			showErr(err)
			return
		}
		errMsg.Set("")
		plan.Set(p)
		step.Set(recoveryStepKey)
	}
	apply := func() {
		p := plan.Get()
		if p == nil || busy.Get() {
			return
		}
		auth, ok := prompt.auth()
		if !ok {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		step.Set(recoveryStepApply)
		go func() {
			err := p.Apply(context.Background(), auth)
			cx.Post(func() {
				busy.Set(false)
				if prompt.handle(cx, err, errMsg) {
					return
				}
				if err != nil {
					showErr(err)
					return
				}
				if spec.OnDone != nil {
					spec.OnDone()
				}
			})
		}()
	}
	copyKey := func() {
		if p := plan.Get(); p != nil {
			cx.SetClipboard(p.Key)
			a.showToast(locales.RecoveryKeyCopied(cx))
		}
	}
	saveKey := func() {
		p := plan.Get()
		if p == nil {
			return
		}
		cx.SaveFile(core.SaveOptions{Name: recoveryKeyFileName, MIME: "text/plain", Data: []byte(p.Key + "\n")}, func(saved bool, path string, err error) {
			switch {
			case err != nil:
				showErr(err)
			case saved:
				a.showToast(locales.DlSavedToast(cx, savedToastName(path, recoveryKeyFileName)))
			}
		})
	}
	cancel := func(actions []core.Node) []core.Node {
		if spec.CancelLabel == nil {
			return actions
		}
		return append(actions, a.adwCompactButton(cx, spec.CancelLabel, adwButtonFlat, func() {
			if !busy.Get() && spec.OnCancel != nil {
				spec.OnCancel()
			}
		}))
	}

	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch step.Get() {
		case recoveryStepKey:
			return a.verificationStep(cx, func() string { return locales.RecoveryKeyTitle(cx) }, spec.HeadingSize,
				func() string { return locales.RecoveryKeyDesc(cx) },
				a.recoveryKeyView(cx, plan.GetUntracked().Key, copyKey, saveKey),
				cancel([]core.Node{
					withTestID(a.adwPillButton(cx, func() string { return locales.CommonContinue(cx) }, adwButtonSuggested, apply), "recovery-continue"),
				})...,
			)
		case recoveryStepApply:
			return core.Dynamic(func(cx *core.Scope) core.Node {
				switch {
				case prompt.need.Get() != nil:
					return a.verificationStep(cx, func() string { return locales.RecoveryConfirmTitle(cx) }, spec.HeadingSize,
						func() string { return locales.RecoveryConfirmDesc(cx) },
						a.uiaPromptView(cx, prompt, nil, apply),
						cancel([]core.Node{
							withTestID(a.adwPillButton(cx, func() string { return locales.CommonContinue(cx) }, adwButtonSuggested, apply), "recovery-continue"),
						})...,
					)
				case busy.Get():
					return a.verificationStep(cx, func() string { return locales.RecoveryApplyingTitle(cx) }, spec.HeadingSize,
						func() string { return locales.RecoveryApplyingDesc(cx) },
						a.verificationSpinner(),
					)
				}
				return a.verificationStep(cx, func() string { return locales.RecoveryFailedTitle(cx) }, spec.HeadingSize,
					func() string { return locales.RecoveryFailedDesc(cx) },
					nil,
					cancel([]core.Node{
						withTestID(a.adwPillButton(cx, func() string { return locales.RecoveryTryAgain(cx) }, adwButtonSuggested, apply), "recovery-continue"),
					})...,
				)
			})
		}
		kind := adwButtonSuggested
		if spec.Intro.Destructive {
			kind = adwButtonDestructive
		}
		return a.verificationStep(cx, spec.Intro.Title, spec.HeadingSize, spec.Intro.Description, nil,
			cancel([]core.Node{
				withTestID(a.adwPillButton(cx, spec.Intro.Action, kind, begin), "recovery-begin"),
			})...,
		)
	})
}

// recoveryKeyLines breaks key into lines of six groups, so it never wraps
// inside a group.
func recoveryKeyLines(key string) string {
	groups := strings.Fields(key)
	var b strings.Builder
	for i, g := range groups {
		switch {
		case i == 0:
		case i%6 == 0:
			b.WriteByte('\n')
		default:
			b.WriteByte(' ')
		}
		b.WriteString(g)
	}
	return b.String()
}

// recoveryKeyView shows key in a card the user can select from, with
// buttons to copy it or save it to a file.
func (a *App) recoveryKeyView(cx *core.Scope, key string, copyKey, saveKey func()) core.Node {
	return core.View{
		Style: core.Style{Gap: uiPt(10)},
		Children: []core.Node{
			core.View{
				TestID: "recovery-key",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Background:   p.Card,
						CornerRadius: uiPt(12),
						BorderWidth:  1,
						BorderColor:  p.Border,
						Padding:      core.All(uiPt(14)),
						AlignItems:   core.AlignCenter,
					}
				},
				Children: []core.Node{
					core.Text{
						Content:    recoveryKeyLines(key),
						Selectable: core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(15), LineHeight: uiPt(22), Color: a.roles().Text, TextAlign: core.TextAlignCenter}
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Gap: uiPt(8)},
				Children: []core.Node{
					a.adwCompactButton(cx, func() string { return locales.RecoveryKeyCopy(cx) }, adwButtonRegular, copyKey),
					a.adwCompactButton(cx, func() string { return locales.RecoveryKeySave(cx) }, adwButtonRegular, saveKey),
				},
			},
		},
	}
}
