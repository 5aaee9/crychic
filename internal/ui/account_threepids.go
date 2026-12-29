// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"maps"
	"strings"

	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

// threePIDBackend is the server side of the email and phone groups.
// *identity.Client implements it; tests replace it.
type threePIDBackend interface {
	ThreePIDs(ctx context.Context) ([]identity.ThreePID, error)
	RequestEmailValidation(ctx context.Context, email string) (*identity.ThreePIDValidation, error)
	RequestPhoneValidation(ctx context.Context, phone string) (*identity.ThreePIDValidation, error)
	SubmitPhoneCode(ctx context.Context, v *identity.ThreePIDValidation, code string) error
	AddThreePID(ctx context.Context, v *identity.ThreePIDValidation, auth *uia.Auth) error
	DeleteThreePID(ctx context.Context, p identity.ThreePID) error
}

func (a *App) threePIDBackend() threePIDBackend {
	if a.threePIDAPI != nil {
		return a.threePIDAPI
	}
	if a.matrix == nil {
		return nil
	}
	backend := a.matrix.Identity()
	if backend == nil {
		return nil
	}
	return backend
}

// threePIDState is the account's email addresses and phone numbers and the
// dialogs that change them.
type threePIDState struct {
	settingsCx *core.Scope
	// list is nil until loaded; read it through App.threePIDs, which drops a
	// list loaded for another account.
	list    *core.Signal[*threePIDList]
	loading *core.Signal[bool]
	err     *core.Signal[string]
	// discovery holds the last confirmed lookup state for (userID, serverURL).
	discovery        *core.Signal[*threePIDDiscovery]
	discoveryLoading *core.Signal[bool]
	discoveryErr     *core.Signal[string]
	discoveryTried   *core.Signal[string]
	discoveryBusy    *core.Signal[identity.ThreePID]
}

type threePIDDiscovery struct {
	userID    id.UserID
	serverURL string
	bound     map[identity.ThreePID]bool
}

type threePIDList struct {
	userID id.UserID
	items  []identity.ThreePID
}

func newThreePIDState(cx *core.Scope) threePIDState {
	return threePIDState{
		list:             core.NewSignal[*threePIDList](cx, nil),
		loading:          core.NewSignal(cx, false),
		err:              core.NewSignal(cx, ""),
		discovery:        core.NewSignal[*threePIDDiscovery](cx, nil),
		discoveryLoading: core.NewSignal(cx, false),
		discoveryErr:     core.NewSignal(cx, ""),
		discoveryTried:   core.NewSignal(cx, ""),
		discoveryBusy:    core.NewSignal(cx, identity.ThreePID{}),
	}
}

// Add and remove dialogs dismiss before refreshing the shared list. Keep reads
// on the settings scope so closing a child dialog doesn't drop the result.
func (st *threePIDState) bindSettings(cx *core.Scope) {
	st.settingsCx = cx
	cx.Cleanup(func() {
		if st.settingsCx != cx {
			return
		}
		st.settingsCx = nil
		if st.loading.GetUntracked() {
			st.loading.Set(false)
			st.list.Set(nil)
		}
		if st.discoveryLoading.GetUntracked() {
			st.discoveryLoading.Set(false)
			st.discoveryTried.Set("")
		}
	})
}

// threePIDs returns the signed-in account's addresses, or nil until loaded.
func (a *App) threePIDs() []identity.ThreePID {
	a.observeAccountState()
	l := a.threePID.list.Get()
	if l == nil || l.userID != a.ownUserID() {
		return nil
	}
	return l.items
}

func (a *App) threePIDsLoaded() bool {
	a.observeAccountState()
	l := a.threePID.list.Get()
	return l != nil && l.userID == a.ownUserID()
}

func (a *App) refreshThreePIDs(cx *core.Scope) {
	st := a.threePID
	backend := a.threePIDBackend()
	if backend == nil || cx == nil || cx.Disposed() {
		return
	}
	cx = cmp.Or(st.settingsCx, cx)
	userID := a.ownUserID()
	if runScopedOpResult(cx, scopedOpResultOptions[[]identity.ThreePID]{
		Busy:            st.loading,
		CancelOnDispose: true,
		Guard:           a.sameMatrix(a.matrix),
		Work:            backend.ThreePIDs,
		OnDone: func(items []identity.ThreePID, err error) {
			if a.ownUserID() != userID {
				return
			}
			if err != nil {
				st.err.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			st.list.Set(&threePIDList{userID: userID, items: items})
			st.discoveryTried.Set("")
		},
	}) {
		st.err.Set("")
	}
}

func (a *App) threePIDDiscovery() *threePIDDiscovery {
	if !a.hasIdentityServerConfigured() {
		return nil
	}
	d := a.threePID.discovery.Get()
	if d == nil || d.userID != a.ownUserID() || d.serverURL != a.identityServerConfig().BaseURL {
		return nil
	}
	return d
}

func (a *App) resetThreePIDDiscovery() {
	a.threePID.discovery.Set(nil)
	a.threePID.discoveryErr.Set("")
	a.threePID.discoveryTried.Set("")
}

func (a *App) setThreePIDDiscoveryBound(p identity.ThreePID, bound bool) {
	uid := a.ownUserID()
	serverURL := a.identityServerConfig().BaseURL
	if uid == "" || serverURL == "" {
		return
	}
	cur := a.threePID.discovery.GetUntracked()
	next := make(map[identity.ThreePID]bool)
	if cur != nil && cur.userID == uid && cur.serverURL == serverURL {
		maps.Copy(next, cur.bound)
	}
	next[p] = bound
	a.threePID.discovery.Set(&threePIDDiscovery{userID: uid, serverURL: serverURL, bound: next})
}

func (a *App) refreshThreePIDDiscovery(cx *core.Scope) {
	st := a.threePID
	backend := a.identityDiscoveryBackend()
	if backend == nil || cx == nil || cx.Disposed() || !a.hasIdentityServerConfigured() {
		return
	}
	items := a.threePIDs()
	if len(items) == 0 {
		return
	}
	cx = cmp.Or(st.settingsCx, cx)
	uid := a.ownUserID()
	serverURL := a.identityServerConfig().BaseURL
	locale := i18n.Language(cx)
	if runScopedOpResult(cx, scopedOpResultOptions[map[identity.ThreePID]id.UserID]{
		Busy:            st.discoveryLoading,
		CancelOnDispose: true,
		Guard:           a.sameMatrix(a.matrix),
		Work: func(ctx context.Context) (map[identity.ThreePID]id.UserID, error) {
			return backend.LookupThreePIDs(ctx, items, locale)
		},
		OnDone: func(mappings map[identity.ThreePID]id.UserID, err error) {
			if a.ownUserID() != uid || a.identityServerConfig().BaseURL != serverURL {
				return
			}
			if err != nil {
				st.discovery.Set(nil)
				st.discoveryErr.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			bound := make(map[identity.ThreePID]bool, len(items))
			for _, p := range items {
				bound[p] = mappings[p] == uid
			}
			st.discovery.Set(&threePIDDiscovery{userID: uid, serverURL: serverURL, bound: bound})
		},
	}) {
		st.discoveryTried.Set(string(uid) + "|" + serverURL)
		st.discoveryErr.Set("")
	}
}

func (a *App) unbindThreePID(cx *core.Scope, p identity.ThreePID) {
	st := a.threePID
	backend := a.identityDiscoveryBackend()
	if backend == nil || cx == nil || cx.Disposed() || st.discoveryBusy.GetUntracked() != (identity.ThreePID{}) {
		return
	}
	uid := a.ownUserID()
	serverURL := a.identityServerConfig().BaseURL
	if a.runRootOp(scopedOpOptions{
		Guard:   a.sameMatrix(a.matrix),
		Finally: func() { st.discoveryBusy.Set(identity.ThreePID{}) },
		Work:    func(ctx context.Context) error { return backend.UnbindThreePID(ctx, p) },
		OnDone: func(err error) {
			if a.ownUserID() != uid || a.identityServerConfig().BaseURL != serverURL {
				return
			}
			if err == nil {
				a.setThreePIDDiscoveryBound(p, false)
			}
			if cx.Disposed() {
				return
			}
			if err != nil {
				a.showErrorToast(err, locales.AccountDiscoveryUnbindFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			a.showToast(locales.AccountDiscoveryUnbound(cx, threePIDDisplay(p)))
		},
	}) {
		st.discoveryBusy.Set(p)
	}
}

// canChangeThreePIDs reports whether addresses can be added and removed:
// Crychic must manage the account and the server must allow changes.
func (a *App) canChangeThreePIDs() bool {
	a.observeService()
	return a.accountVia().clientServer() && a.serverCapabilities().CanChangeThreePIDs
}

// threePIDDisplay is an address as the user would write it.
func threePIDDisplay(p identity.ThreePID) string {
	if p.Medium == identity.ThreePIDPhone && !strings.HasPrefix(p.Address, "+") {
		return "+" + p.Address
	}
	return p.Address
}

// threePIDGroups lists the account's email addresses and phone numbers. A
// server that does not allow changes still shows the addresses it has.
func (a *App) threePIDGroups(cx *core.Scope) core.Node {
	cx.Effect(func() {
		if a.accountVia().clientServer() && !a.threePIDsLoaded() {
			cx.Untrack(func() { a.refreshThreePIDs(cx) })
		}
	})
	cx.Effect(func() {
		if !a.accountVia().clientServer() || !a.threePIDsLoaded() || !a.hasIdentityServerConfigured() {
			return
		}
		items := a.threePIDs()
		if len(items) == 0 {
			return
		}
		key := string(a.ownUserID()) + "|" + a.identityServerConfig().BaseURL
		if a.threePID.discoveryTried.Get() != key && !a.threePID.discoveryLoading.Get() {
			cx.Untrack(func() { a.refreshThreePIDDiscovery(cx) })
		}
	})
	return core.View{
		Style: core.Style{Gap: uiPt(18)},
		Children: []core.Node{
			a.threePIDGroup(cx, identity.ThreePIDEmail),
			a.threePIDGroup(cx, identity.ThreePIDPhone),
			core.Show{
				When: func() bool { return a.accountVia().clientServer() && a.threePID.err.Get() != "" },
				Then: func(cx *core.Scope) core.Node { return a.inlineError(a.threePID.err) },
			},
		},
	}
}

func (a *App) threePIDGroup(cx *core.Scope, medium identity.ThreePIDMedium) core.Node {
	title, addLabel, testID := locales.AccountGroupEmail, locales.AccountAddEmail, "account-add-email"
	if medium == identity.ThreePIDPhone {
		title, addLabel, testID = locales.AccountGroupPhone, locales.AccountAddPhone, "account-add-phone"
	}
	items := func() []identity.ThreePID {
		var out []identity.ThreePID
		for _, p := range a.threePIDs() {
			if p.Medium == medium {
				out = append(out, p)
			}
		}
		return out
	}
	return core.Show{
		When: func() bool {
			return a.threePIDsLoaded() && a.accountVia().clientServer() && (a.canChangeThreePIDs() || len(items()) > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				list := items()
				canChange := a.canChangeThreePIDs()
				rows := make([]core.Node, 0, len(list)+1)
				for _, p := range list {
					rows = append(rows, a.threePIDRow(cx, p, canChange))
				}
				if canChange {
					rows = append(rows, withTestID(a.adwActionRowFunc(cx, func() string { return addLabel(cx) }, nil,
						a.adwChevronIcon(), func() { a.openAddThreePIDDialog(medium) }), testID))
				}
				return a.adwPreferencesGroupFunc(cx, func() string { return title(cx) }, nil, rows...)
			})
		},
	}
}

func (a *App) threePIDRow(cx *core.Scope, p identity.ThreePID, canRemove bool) core.Node {
	var remove core.Node
	if canRemove {
		label := locales.AccountRemoveEmail
		if p.Medium == identity.ThreePIDPhone {
			label = locales.AccountRemovePhone
		}
		remove = withTestID(a.adwIconButtonFunc(cx, lucide.Trash, func() string { return label(cx) }, nil, func() {
			a.openRemoveThreePIDDialog(p)
		}), "account-remove-"+p.Address)
	}
	if !a.hasIdentityServerConfigured() {
		return a.adwActionRowFunc(cx, func() string { return threePIDDisplay(p) }, nil, remove, nil)
	}
	st := a.threePID
	subtitle := func() string {
		if d := a.threePIDDiscovery(); d != nil {
			if d.bound[p] {
				return locales.AccountDiscoveryShared(cx)
			}
			return locales.AccountDiscoveryNotShared(cx)
		}
		if st.discoveryLoading.Get() {
			return locales.AccountDiscoveryChecking(cx)
		}
		return locales.AccountDiscoveryUnknown(cx)
	}
	checked := func() bool {
		if d := a.threePIDDiscovery(); d != nil {
			return d.bound[p]
		}
		return false
	}
	disabled := func() bool {
		return a.threePIDDiscovery() == nil || st.discoveryBusy.Get() != (identity.ThreePID{})
	}
	suffixChildren := []core.Node{
		core.View{
			Style: core.Style{
				Width:          core.Pt(uiPt(16)),
				Height:         core.Pt(uiPt(16)),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return st.discoveryBusy.Get() == p },
					Then: func(cx *core.Scope) core.Node {
						return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
					},
				},
			},
		},
		a.adwSwitch(
			cx,
			func() string { return locales.AccountDiscoverySwitch(cx, threePIDDisplay(p)) },
			checked,
			disabled,
			func(next bool) {
				if next {
					a.openBindThreePIDDialog(p)
					return
				}
				a.unbindThreePID(cx, p)
			},
		),
	}
	if remove != nil {
		suffixChildren = append(suffixChildren, remove)
	}
	suffix := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(8),
			FlexShrink: core.NoShrink,
		},
		Children: suffixChildren,
	}
	return a.adwActionRowFunc(cx, func() string { return threePIDDisplay(p) }, subtitle, suffix, nil)
}
