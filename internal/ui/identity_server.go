// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/identity"
	"crychic/internal/state"
)

// identityServerBackend is the Matrix side of Identity Server settings and terms.
// *identity.Client implements it; tests replace it.
type identityServerBackend interface {
	IdentityServerState() state.IdentityServerState
	ConnectIdentityServer(ctx context.Context, rawURL, locale string) (string, error)
	AcceptIdentityTerms(ctx context.Context, baseURL string, urls []string) error
	DisconnectIdentityServer(ctx context.Context) error
}

func (a *App) identityServerBackend() identityServerBackend {
	if a.identityServerAPI != nil {
		return a.identityServerAPI
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.Identity()
}

// identityDiscoveryBackend is the Matrix side of 3PID lookup, bind and unbind.
// *identity.Client implements it; tests replace it.
type identityDiscoveryBackend interface {
	LookupThreePIDs(ctx context.Context, items []identity.ThreePID, locale string) (map[identity.ThreePID]id.UserID, error)
	LookupThreePID(ctx context.Context, medium identity.ThreePIDMedium, address, locale string) (id.UserID, error)
	RequestIdentityEmailValidation(ctx context.Context, email, locale string) (*identity.ThreePIDValidation, error)
	RequestIdentityPhoneValidation(ctx context.Context, phone, locale string) (*identity.ThreePIDValidation, error)
	SubmitIdentityPhoneCode(ctx context.Context, v *identity.ThreePIDValidation, code, locale string) error
	BindThreePID(ctx context.Context, v *identity.ThreePIDValidation, locale string) error
	UnbindThreePID(ctx context.Context, p identity.ThreePID) error
}

func (a *App) identityDiscoveryBackend() identityDiscoveryBackend {
	if a.identityDiscoveryAPI != nil {
		return a.identityDiscoveryAPI
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.Identity()
}

type identityTermsPrompt struct {
	ServerURL  string
	Policies   []identity.IdentityPolicy
	onAccepted func()
}

type identityServerState struct {
	connectOpen *core.Signal[bool]
	serverInput *core.Signal[string]
	busy        *core.Signal[bool]
	err         *core.Signal[string]
	termsPrompt *core.Signal[*identityTermsPrompt]
}

func newIdentityServerState(cx *core.Scope) identityServerState {
	return identityServerState{
		connectOpen: core.NewSignal(cx, false),
		serverInput: core.NewSignal(cx, ""),
		busy:        core.NewSignal(cx, false),
		err:         core.NewSignal(cx, ""),
		termsPrompt: core.NewSignal[*identityTermsPrompt](cx, nil),
	}
}

func (a *App) hasIdentityServerConfigured() bool {
	cfg := a.identityServerConfig()
	return cfg.Mode == state.IdentityServerConfigured && cfg.BaseURL != ""
}

func (a *App) openIdentityServerSettings(cx *core.Scope) {
	if a.settingsReveal != nil {
		a.settingsReveal.Set(locales.SettingsPrivacyGroupIdentityServer(cx))
	}
	a.openSettingsTab("privacy")
}

func (a *App) identityServerConfig() state.IdentityServerState {
	_ = a.rev.Get()
	if a.identityServerAPI != nil {
		return a.identityServerAPI.IdentityServerState()
	}
	var cfg state.IdentityServerState
	a.store.WithRLock(func(st *state.Store) {
		cfg = st.IdentityServer
	})
	return cfg
}

func (a *App) openIdentityTerms(termsErr *identity.IdentityTermsRequiredError, onAccepted func()) {
	if termsErr == nil || a.identityServer.termsPrompt == nil {
		return
	}
	a.identityServer.termsPrompt.Set(&identityTermsPrompt{
		ServerURL:  termsErr.ServerURL,
		Policies:   termsErr.Policies,
		onAccepted: onAccepted,
	})
}

func (a *App) connectIdentityServer(cx *core.Scope, rawURL string) {
	st := a.identityServer
	backend := a.identityServerBackend()
	if st.busy.GetUntracked() || backend == nil {
		return
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		st.err.Set(locales.ErrIdentityServerInvalidURL(cx))
		return
	}
	locale := i18n.Language(cx)
	st.busy.Set(true)
	st.err.Set("")
	go func() {
		connectedURL, err := backend.ConnectIdentityServer(context.Background(), rawURL, locale)
		cx.Post(func() {
			st.busy.Set(false)
			if err != nil {
				var termsErr *identity.IdentityTermsRequiredError
				if errors.As(err, &termsErr) {
					a.openIdentityTerms(termsErr, func() {
						a.connectIdentityServer(cx, termsErr.ServerURL)
					})
					return
				}
				st.err.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			st.serverInput.Set("")
			st.connectOpen.Set(false)
			a.NotifyStateChanged()
			a.showToast(locales.SettingsPrivacyIdentityConnected(cx, connectedURL))
		})
	}()
}

func (a *App) disconnectIdentityServer(cx *core.Scope) {
	st := a.identityServer
	backend := a.identityServerBackend()
	if st.busy.GetUntracked() || backend == nil {
		return
	}
	st.busy.Set(true)
	st.err.Set("")
	go func() {
		err := backend.DisconnectIdentityServer(context.Background())
		cx.Post(func() {
			st.busy.Set(false)
			if err != nil {
				st.err.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			a.NotifyStateChanged()
			a.showToast(locales.SettingsPrivacyIdentityDisconnected(cx))
		})
	}()
}

func (a *App) identityServerGroup(cx *core.Scope) core.Node {
	st := a.identityServer

	return core.View{
		Style: core.Style{Gap: uiPt(4)},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				cfg := a.identityServerConfig()
				var rows []core.Node
				if cfg.Mode == state.IdentityServerConfigured && cfg.BaseURL != "" {
					baseURL := cfg.BaseURL
					rows = append(rows, a.adwMonoActionRowFunc(
						cx,
						func() string { return locales.SettingsPrivacyIdentityConnectedLabel(cx) },
						func() string { return baseURL },
						withTestID(
							a.adwCompactButtonBusy(
								cx,
								func() string { return locales.SettingsPrivacyIdentityDisconnect(cx) },
								adwButtonDestructive,
								nil,
								st.busy.Get,
								func() { a.disconnectIdentityServer(cx) },
							),
							"identity-server-disconnect",
						),
						nil,
					))
				} else {
					if cfg.SuggestedURL != "" {
						suggested := cfg.SuggestedURL
						rows = append(rows, a.adwMonoActionRowFunc(
							cx,
							func() string { return locales.SettingsPrivacyIdentitySuggested(cx) },
							func() string { return suggested },
							withTestID(
								a.adwCompactButtonBusy(
									cx,
									func() string { return locales.SettingsPrivacyIdentityUseSuggested(cx) },
									adwButtonRegular,
									st.busy.Get,
									func() bool { return false },
									func() { a.connectIdentityServer(cx, suggested) },
								),
								"identity-server-use-suggested",
							),
							nil,
						))
					}
					rows = append(rows, withTestID(
						a.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsPrivacyIdentityConnectTitle(cx) },
							nil,
							a.adwChevronIcon(),
							func() {
								st.err.Set("")
								st.connectOpen.Set(true)
							},
						),
						"identity-server-open-connect",
					))
				}
				return a.adwPreferencesGroupFunc(
					cx,
					func() string { return locales.SettingsPrivacyGroupIdentityServer(cx) },
					func() string { return locales.SettingsPrivacyIdentityServerDesc(cx) },
					rows...,
				)
			}),
			core.Show{
				When: func() bool { return !st.connectOpen.Get() && st.err.Get() != "" },
				Then: func(cx *core.Scope) core.Node { return a.inlineError(st.err) },
			},
		},
	}
}

func (a *App) identityConnectDialog(cx *core.Scope) core.Node {
	st := a.identityServer

	closePopup := func() {
		if st.busy.Get() {
			return
		}
		st.connectOpen.Set(false)
		st.serverInput.Set("")
		st.err.Set("")
	}
	submit := func() {
		a.connectIdentityServer(cx, st.serverInput.GetUntracked())
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: st.connectOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.SettingsPrivacyIdentityConnectTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.SettingsPrivacyIdentityServerDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
						},
					},
					a.adwBoxedList(cx,
						withTestID(
							a.adwEntryRowFunc(
								cx,
								func() string { return locales.SettingsPrivacyIdentityAddress(cx) },
								func() string { return "vector.im" },
								st.serverInput,
								false,
								submit,
							),
							"identity-server-entry",
						),
					),
					a.inlineError(st.err),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			withTestID(
				a.adwCompactButtonBusy(
					cx,
					func() string { return locales.SettingsPrivacyIdentityConnect(cx) },
					adwButtonSuggested,
					func() bool { return strings.TrimSpace(st.serverInput.Get()) == "" },
					st.busy.Get,
					submit,
				),
				"identity-server-connect",
			),
		},
	})
}

func (a *App) identityTermsDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	closePopup := func() {
		busy.Set(false)
		errMsg.Set("")
		a.identityServer.termsPrompt.Set(nil)
	}

	agree := func() {
		prompt := a.identityServer.termsPrompt.GetUntracked()
		backend := a.identityServerBackend()
		if prompt == nil || busy.GetUntracked() || backend == nil {
			return
		}
		urls := make([]string, 0, len(prompt.Policies))
		for _, p := range prompt.Policies {
			if p.URL != "" {
				urls = append(urls, p.URL)
			}
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := backend.AcceptIdentityTerms(context.Background(), prompt.ServerURL, urls)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				onAccepted := prompt.onAccepted
				closePopup()
				if onAccepted != nil {
					onAccepted()
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.identityServer.termsPrompt.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.IdentityTermsTitle(cx) },
		Width:     uiPt(440),
		Body: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				prompt := a.identityServer.termsPrompt.Get()
				if prompt == nil {
					return core.View{}
				}
				serverURL := prompt.ServerURL
				rows := make([]core.Node, 0, len(prompt.Policies))
				for _, item := range prompt.Policies {
					p := item
					name := p.Name
					if name == "" {
						name = p.ID
					}
					policyURL := p.URL
					rows = append(rows, a.adwMonoActionRowFunc(
						cx,
						func() string { return name },
						func() string { return policyURL },
						a.adwExternalLinkIcon(),
						func() { cx.OpenURL(policyURL, nil) },
					))
				}
				return core.View{
					Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.IdentityTermsDesc(cx, serverURL) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
							},
						},
						a.adwBoxedList(cx, rows...),
						a.inlineError(errMsg),
					},
				}
			}),
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.IdentityTermsAgree(cx) }, adwButtonSuggested, nil, busy.Get, agree),
				"identity-terms-agree",
			),
		},
	})
}
