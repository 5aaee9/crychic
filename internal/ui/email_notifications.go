// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix/identity"
)

// emailNotifyBackend reads and sets which addresses the homeserver mails
// notifications to; tests replace it.
type emailNotifyBackend interface {
	EmailNotificationAddresses(ctx context.Context) ([]string, error)
	SetEmailNotifications(ctx context.Context, address string, on bool, lang string) error
}

func (a *App) emailNotifyBackend() emailNotifyBackend {
	if a.emailNotifyAPI != nil {
		return a.emailNotifyAPI
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// emailNotifyGroup lets the homeserver mail notifications to each email
// address on the account. It shows once both the addresses and the
// account's pushers are known, and only for accounts with an address.
func (a *App) emailNotifyGroup(cx *core.Scope) core.Node {
	api := a.emailNotifyBackend()
	if api == nil {
		return nil
	}
	enabled := core.NewSignal[*[]string](cx, nil)
	busy := core.NewSignal(cx, "")
	if !a.threePIDsLoaded() {
		a.refreshThreePIDs(cx)
	}
	go func() {
		list, err := api.EmailNotificationAddresses(context.Background())
		cx.Post(func() {
			if err == nil {
				enabled.Set(&list)
			}
		})
	}()
	emails := func() []string {
		var out []string
		for _, p := range a.threePIDs() {
			if p.Medium == identity.ThreePIDEmail {
				out = append(out, p.Address)
			}
		}
		return out
	}
	set := func(address string, on bool) {
		if busy.Get() != "" {
			return
		}
		busy.Set(address)
		lang := cx.Env().Locale()
		go func() {
			err := api.SetEmailNotifications(context.Background(), address, on, lang)
			cx.Post(func() {
				busy.Set("")
				if err != nil {
					a.showErrorToast(err, locales.SettingsNotifEmailFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				next := slices.DeleteFunc(slices.Clone(*enabled.GetUntracked()), func(s string) bool { return s == address })
				if on {
					next = append(next, address)
				}
				enabled.Set(&next)
			})
		}()
	}
	return core.Show{
		When: func() bool { return enabled.Get() != nil && a.threePIDsLoaded() && len(emails()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				var rows []core.Node
				for _, address := range emails() {
					rows = append(rows, a.adwSwitchRowFunc(cx,
						func() string { return address },
						nil,
						func() bool { return slices.Contains(*enabled.Get(), address) },
						func() bool { return busy.Get() != "" },
						func(on bool) { set(address, on) }))
				}
				return withTestID(a.adwPreferencesGroupFunc(cx,
					func() string { return locales.SettingsNotifGroupEmail(cx) },
					func() string { return locales.SettingsNotifGroupEmailDesc(cx) },
					rows...), "settings-email-notifications")
			})
		},
	}
}
