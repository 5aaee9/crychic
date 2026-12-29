// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// accountModerationBackend locks and suspends accounts as a server
// administrator; tests replace it.
type accountModerationBackend interface {
	GetAccountModeration(ctx context.Context, userID id.UserID) (matrix.AccountModeration, bool, error)
	SetAccountLocked(ctx context.Context, userID id.UserID, locked bool) error
	SetAccountSuspended(ctx context.Context, userID id.UserID, suspended bool) error
}

func (a *App) accountModerationBackend() accountModerationBackend {
	if a.accountModerationAPI != nil {
		return a.accountModerationAPI
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// accountModerationGroup lets a server administrator lock or suspend
// another account on their homeserver. It shows only once the server says
// the signed-in user may, so it stays hidden for everyone else.
func (a *App) accountModerationGroup(cx *core.Scope, userID id.UserID) core.Node {
	api := a.accountModerationBackend()
	if api == nil || userID.Homeserver() != a.ownUserID().Homeserver() {
		return nil
	}
	type accountStatus struct {
		matrix.AccountModeration
		allowed bool
	}
	status := core.NewSignal(cx, accountStatus{})
	busy := core.NewSignal(cx, false)
	sameAccount := a.sameMatrix(a.matrix)
	runScopedOpResult(cx, scopedOpResultOptions[accountStatus]{
		CancelOnDispose: true,
		Guard:           sameAccount,
		Work: func(ctx context.Context) (accountStatus, error) {
			st, ok, err := api.GetAccountModeration(ctx, userID)
			return accountStatus{AccountModeration: st, allowed: ok}, err
		},
		OnDone: func(st accountStatus, err error) {
			if err == nil && st.allowed {
				status.Set(st)
			}
		},
	})

	set := func(apply func(context.Context) error, update func(*matrix.AccountModeration), done func(*core.Scope) string) {
		if !sameAccount() {
			return
		}
		runScopedOp(cx, scopedOpOptions{
			Busy:  busy,
			Guard: sameAccount,
			Work:  apply,
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, locales.DetailsAccountModerationFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				next := status.GetUntracked()
				update(&next.AccountModeration)
				status.Set(next)
				a.showToast(done(cx))
			},
		})
	}

	return core.Show{
		When: func() bool { return status.Get().allowed },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsServerAdmin(cx) }, nil,
				withTestID(a.adwSwitchRowFunc(cx,
					func() string { return locales.DetailsLockAccount(cx) },
					func() string { return locales.DetailsLockAccountDesc(cx) },
					func() bool { return status.Get().Locked }, busy.Get,
					func(on bool) {
						set(func(ctx context.Context) error { return api.SetAccountLocked(ctx, userID, on) },
							func(m *matrix.AccountModeration) { m.Locked = on },
							func(cx *core.Scope) string {
								if on {
									return locales.DetailsAccountLocked(cx)
								}
								return locales.DetailsAccountUnlocked(cx)
							})
					}), "user-details-lock-account"),
				withTestID(a.adwSwitchRowFunc(cx,
					func() string { return locales.DetailsSuspendAccount(cx) },
					func() string { return locales.DetailsSuspendAccountDesc(cx) },
					func() bool { return status.Get().Suspended }, busy.Get,
					func(on bool) {
						set(func(ctx context.Context) error { return api.SetAccountSuspended(ctx, userID, on) },
							func(m *matrix.AccountModeration) { m.Suspended = on },
							func(cx *core.Scope) string {
								if on {
									return locales.DetailsAccountSuspended(cx)
								}
								return locales.DetailsAccountUnsuspended(cx)
							})
					}), "user-details-suspend-account"),
			)
		},
	}
}
