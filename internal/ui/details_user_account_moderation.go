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
	status := core.NewSignal[*matrix.AccountModeration](cx, nil)
	busy := core.NewSignal(cx, false)
	go func() {
		st, ok, err := api.GetAccountModeration(context.Background(), userID)
		cx.Post(func() {
			if err == nil && ok {
				status.Set(&st)
			}
		})
	}()

	set := func(apply func(context.Context) error, update func(*matrix.AccountModeration), done func(*core.Scope) string) {
		if busy.Get() {
			return
		}
		busy.Set(true)
		go func() {
			err := apply(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.DetailsAccountModerationFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				next := *status.GetUntracked()
				update(&next)
				status.Set(&next)
				a.showToast(done(cx))
			})
		}()
	}

	return core.Show{
		When: func() bool { return status.Get() != nil },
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
