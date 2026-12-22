// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/custody"
	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// ensureLoginSession returns the session to sign in with, or nil after telling
// the login page why there is none. It blocks, so call it off the UI thread.
func (a *App) ensureLoginSession() *matrix.AccountSession {
	pending, err := a.accounts.EnsureLoginSession(context.Background())
	a.postToRoot(func(*core.Scope) { a.SetLoginSessionError(err) })
	return pending
}

// SetLoginSessionError makes the login page show err in place of the
// homeserver list; nil brings the list back. UI thread only.
func (a *App) SetLoginSessionError(err error) { a.loginSessionErr.Set(err) }

// loginUnavailableView explains why nobody can sign in. When only encryption
// is in the way, the user may turn it off: nothing does that on its own.
func (a *App) loginUnavailableView(cx *core.Scope) core.Node {
	retrying := core.NewSignal(cx, false)
	turningOff := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	needsStorage := func() bool {
		return errors.Is(a.loginSessionErr.Get(), custody.ErrDatabaseEncryptionUnavailable)
	}
	prepare := func(busy *core.Signal[bool], before func() error) {
		if retrying.GetUntracked() || turningOff.GetUntracked() {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := before()
			var pending *matrix.AccountSession
			if err == nil {
				pending = a.ensureLoginSession()
			}
			a.postToRoot(func(rootCx *core.Scope) {
				busy.Set(false)
				if err != nil {
					errMsg.Set(locales.SettingsSecurityLocalEncryptionErrGeneric(rootCx))
				}
				a.activateLoginSession(pending)
			})
		}()
	}
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(16)},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if needsStorage() {
						return locales.SettingsSecurityLocalEncryptionUnavailable(cx)
					}
					return locales.LoginUnavailableTitle(cx)
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(20), FontWeight: core.FontWeightBold, TextAlign: core.TextAlignCenter, Color: a.roles().Text}
				},
			},
			core.Text{
				ContentFunc: func() string {
					if needsStorage() {
						return locales.LoginEncryptionUnavailableDesc(cx)
					}
					if err := a.loginSessionErr.Get(); err != nil {
						return a.inlineMatrixError(locales.For(cx), err)
					}
					return ""
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), TextAlign: core.TextAlignCenter, Color: a.roles().TextSecondary}
				},
			},
			a.inlineError(errMsg),
			a.adwPillButtonBusy(cx, func() string { return locales.CommonRetry(cx) }, adwButtonSuggested, retrying.Get, func() {
				prepare(retrying, func() error { return nil })
			}),
			core.Show{
				// With accounts left, turning encryption off would decrypt them.
				When: func() bool { return needsStorage() && a.accounts.AccountCount() == 0 },
				Then: func(cx *core.Scope) core.Node {
					return a.adwPillButtonBusy(cx, func() string { return locales.LoginTurnOffEncryption(cx) }, adwButtonRegular, turningOff.Get, func() {
						prepare(turningOff, func() error { return a.accounts.SetDatabaseEncryption(context.Background(), false) })
					})
				},
			},
		},
	}
}
