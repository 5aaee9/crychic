// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
)

// paletteThreePID is how the lookup of an email address or phone number
// typed in People search stands.
type paletteThreePID struct {
	pid identity.ThreePID
	// noServer is set when no identity server is connected to look pid up.
	noServer bool
	loading  bool
	// user is the account pid is bound to, nil while loading or when none is.
	user *matrix.DirectoryUser
	// terms holds the identity server's terms the user must accept first.
	terms *identity.IdentityTermsRequiredError
	err   string
}

func (p paletteThreePID) address() string { return threePIDDisplay(p.pid) }

// paletteThreePIDLookup looks up the email address or phone number in
// People search on the identity server, so the palette finds the
// person it belongs to. The lookup follows the query and the server; other
// state changes leave it be.
func (a *App) paletteThreePIDLookup(cx *core.Scope, plan func() searchPlan) func() paletteThreePID {
	result := core.NewSignalFunc(cx, paletteThreePID{}, nil)
	fetch := &paletteFetch{cx: cx}
	cx.Cleanup(func() { fetch.start(0, nil) })

	target := core.NewMemo(cx, func() identity.ThreePID {
		p := plan()
		if !p.people {
			return identity.ThreePID{}
		}
		pid, _ := identity.ParseThreePIDQuery(p.text)
		return pid
	})
	server := core.NewMemo(cx, func() string {
		if target.Get() == (identity.ThreePID{}) || !a.hasIdentityServerConfigured() {
			return ""
		}
		return a.identityServerConfig().BaseURL
	})

	cx.Effect(func() {
		pid := target.Get()
		serverURL := server.Get()
		cx.Untrack(func() {
			backend := a.identityDiscoveryBackend()
			switch {
			case pid == (identity.ThreePID{}) || backend == nil:
				fetch.start(0, nil)
				result.Set(paletteThreePID{})
				return
			case serverURL == "":
				fetch.start(0, nil)
				result.Set(paletteThreePID{pid: pid, noServer: true})
				return
			}
			result.Set(paletteThreePID{pid: pid, loading: true})
			locale := i18n.Language(cx)
			svc := a.matrix
			fetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				uid, err := backend.LookupThreePID(ctx, pid.Medium, pid.Address, locale)
				var user *matrix.DirectoryUser
				if err == nil && uid != "" {
					u := matrix.DirectoryUser{UserID: uid}
					if svc != nil {
						if profile, perr := svc.LookupUser(ctx, uid); perr == nil {
							u = profile
						}
					}
					user = &u
				}
				if errors.Is(err, context.Canceled) {
					return
				}
				post(func() {
					next := paletteThreePID{pid: pid, user: user}
					var termsErr *identity.IdentityTermsRequiredError
					switch {
					case errors.As(err, &termsErr):
						next.terms = termsErr
					case err != nil:
						next.err = locales.GlobalSearchThreePIDFailed(cx, next.address(), a.inlineMatrixError(locales.For(cx), err))
					}
					result.Set(next)
				})
			})
		})
	})
	return result.Get
}

// paletteThreePIDRows is what People search lists for a looked up address.
type paletteThreePIDRows struct {
	user    *matrix.DirectoryUser
	address string
	// action unblocks the lookup: it connects an identity server or accepts
	// its terms.
	action *paletteAction
	status paletteStatus
}

// threePIDRows turns lookup into rows. Unblocking the lookup leaves the
// palette, and accepting the terms brings it back to look the address up.
func (a *App) threePIDRows(cx *core.Scope, lookup paletteThreePID) paletteThreePIDRows {
	rows := paletteThreePIDRows{
		user:    lookup.user,
		address: lookup.address(),
		status:  paletteStatus{loading: lookup.loading, err: lookup.err},
	}
	switch {
	case lookup.noServer:
		rows.action = &paletteAction{
			id:    "threepid-connect",
			label: locales.GlobalSearchThreePIDConnect(cx, rows.address),
			icon:  lucide.Server,
			run:   func() { a.openIdentityServerSettings(cx) },
		}
	case lookup.terms != nil:
		terms, address := lookup.terms, rows.address
		rows.action = &paletteAction{
			id:    "threepid-terms",
			label: locales.GlobalSearchThreePIDAcceptTerms(cx, rows.address),
			icon:  lucide.ScrollText,
			run: func() {
				a.openIdentityTerms(terms, func() {
					a.openStartDirectChat()
					a.globalSearchQuery.Set(address)
				})
			},
		}
	}
	return rows
}
