// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

// SetProxySecrets binds the protected secret store used for proxy credentials.
func (a *App) SetProxySecrets(store secretstore.Store) { a.proxySecrets = store }

func (a *App) effectiveProxyRoute() netproxy.EffectiveRoute {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if a.proxyRouteRev != nil {
		_ = a.proxyRouteRev.Get()
	}
	if a.proxyPrefs != nil {
		_ = a.proxyPrefs.Get()
	}
	if a.matrix != nil {
		return a.matrix.EffectiveProxyRoute()
	}
	var target string
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			target = st.Account.HomeserverURL
		})
	}
	return netproxy.Default().EffectiveRoute(target)
}

func (a *App) proxySecretStore() secretstore.Store {
	if a.proxySecrets != nil {
		return a.proxySecrets
	}
	return a.translationSecrets
}

func (a *App) openLoginProxy(target string) {
	if a.loginProxyTarget != nil {
		a.loginProxyTarget.Set(strings.TrimSpace(target))
	}
	if a.loginProxyOpen != nil {
		a.loginProxyOpen.Set(true)
	}
}

func (a *App) proxyTestTargetURL(explicit string) string {
	raw := strings.TrimSpace(explicit)
	if raw == "" && a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			raw = strings.TrimSpace(st.Account.HomeserverURL)
		})
	}
	if raw == "" {
		return "https://matrix.org/_matrix/client/versions"
	}
	if strings.HasPrefix(raw, "@") {
		if _, domain, err := id.UserID(raw).Parse(); err == nil && domain != "" {
			raw = domain
		}
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "https://matrix.org/_matrix/client/versions"
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/_matrix/client/versions") {
		u.Path += "/_matrix/client/versions"
	}
	return u.String()
}

// systemProxyDetectable reports whether the system's proxy settings can be read.
var systemProxyDetectable = netproxy.SystemDetectable

func proxyModeLabel(cx *core.Scope, mode config.ProxyMode) string {
	switch mode {
	case config.ProxyModeManual:
		return locales.NetworkProxyModeManual(cx)
	case config.ProxyModeOff:
		return locales.NetworkProxyModeOff(cx)
	default:
		return locales.NetworkProxyModeSystem(cx)
	}
}

func proxySchemeLabel(scheme config.ProxyScheme) string {
	switch scheme {
	case config.ProxySchemeHTTPS:
		return "HTTPS"
	case config.ProxySchemeSOCKS5:
		return "SOCKS5"
	default:
		return "HTTP"
	}
}

func proxySourceLabel(cx *core.Scope, src netproxy.Source) string {
	switch src {
	case netproxy.SourceEnv:
		return locales.NetworkProxySourceEnv(cx)
	case netproxy.SourceSystem:
		return locales.NetworkProxySourceSystem(cx)
	default:
		return ""
	}
}

func formatProxyEndpoint(route netproxy.EffectiveRoute) string {
	scheme := strings.ToUpper(strings.TrimSpace(route.Scheme))
	if scheme == "SOCKS5H" {
		scheme = "SOCKS5"
	}
	if scheme == "" {
		return route.Host
	}
	return scheme + " · " + route.Host
}

func formatSystemProxySummary(cx *core.Scope, route netproxy.EffectiveRoute) string {
	if route.PAC && route.Direct {
		return locales.NetworkProxyPACUnsupported(cx)
	}
	if route.Direct {
		return locales.NetworkProxyNoneDetected(cx)
	}
	endpoint := formatProxyEndpoint(route)
	if src := proxySourceLabel(cx, route.Source); src != "" {
		return locales.NetworkProxySummaryWithSource(cx, endpoint, src)
	}
	return endpoint
}

func formatProxyRouteSummary(cx *core.Scope, route netproxy.EffectiveRoute) string {
	if route.PAC && route.Direct {
		return locales.NetworkProxyPACUnsupported(cx)
	}
	if route.Bypassed {
		return locales.NetworkProxyBypassed(cx)
	}
	if route.Direct {
		return locales.NetworkProxyDirect(cx)
	}
	endpoint := formatProxyEndpoint(route)
	if route.Mode == config.ProxyModeSystem {
		if src := proxySourceLabel(cx, route.Source); src != "" {
			return locales.NetworkProxySummaryWithSource(cx, endpoint, src)
		}
	}
	return endpoint
}

func formatProxyTestLatency(d time.Duration) string {
	ms := math.Max(float64(d)/float64(time.Millisecond), 1)
	return formatLatency(ms)
}

func (a *App) loginProxyDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: a.loginProxyOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.loginProxyOpen.Set(open)
		},
		TitleFunc: func() string { return locales.NetworkProxyGroup(cx) },
		Width:     uiPt(480),
		Height:    uiPt(520),
		Body: []core.Node{
			core.Show{
				When: a.loginProxyOpen.Get,
				Then: func(dialogCx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(14), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
								Children: []core.Node{
									a.proxySettingsForm(dialogCx, func() string {
										if a.loginProxyTarget == nil {
											return ""
										}
										return a.loginProxyTarget.GetUntracked()
									}, false),
								},
							},
						},
					}
				},
			},
		},
	})
}

func (a *App) proxySettingsForm(cx *core.Scope, targetURL func() string, showGroupTitle bool) core.Node {
	initial := config.ProxyPrefs{}
	if a.proxyPrefs != nil {
		initial = a.proxyPrefs.GetUntracked().Clone()
	} else if a.prefsStore != nil {
		initial = a.prefsStore.Get().Proxy
	}
	initScheme := initial.Scheme
	if initScheme == "" {
		initScheme = config.ProxySchemeHTTP
	}
	initPort := ""
	if initial.Port > 0 {
		initPort = strconv.Itoa(initial.Port)
	}

	saved := core.NewSignalFunc(cx, initial, nil)
	mode := core.NewSignal(cx, initial.Mode)
	scheme := core.NewSignal(cx, initScheme)
	host := core.NewSignal(cx, initial.Host)
	port := core.NewSignal(cx, initPort)
	username := core.NewSignal(cx, initial.Username)
	password := core.NewSignal(cx, "")
	hasSavedPassword := core.NewSignal(cx, initial.CredentialID != "")
	clearSavedPassword := core.NewSignal(cx, false)
	bypass := core.NewSignal(cx, config.FormatBypassList(initial.Bypass))

	testing := core.NewSignal(cx, false)
	refreshingSystem := core.NewSignal(cx, false)
	statusKind := core.NewSignal(cx, "")
	statusLatency := core.NewSignal(cx, "")

	var testCancel context.CancelFunc
	var testVersion uint64
	var refreshCancel context.CancelFunc
	var refreshVersion uint64

	cancelTest := func() {
		testVersion++
		if testCancel != nil {
			testCancel()
			testCancel = nil
		}
		testing.Set(false)
	}
	cx.Cleanup(func() {
		cancelTest()
		refreshVersion++
		if refreshCancel != nil {
			refreshCancel()
			refreshCancel = nil
		}
	})

	invalidate := func() {
		cancelTest()
		statusKind.Set("")
		statusLatency.Set("")
	}

	type proxyDraft struct {
		mode                         config.ProxyMode
		scheme                       config.ProxyScheme
		host, port, username, bypass string
		clearSavedPassword           bool
	}
	core.Watch(cx, func() proxyDraft {
		return proxyDraft{
			mode: mode.Get(), scheme: scheme.Get(), host: host.Get(), port: port.Get(),
			username: username.Get(), bypass: bypass.Get(), clearSavedPassword: clearSavedPassword.Get(),
		}
	}, func(proxyDraft) { invalidate() })
	core.Watch(cx, password.Get, func(pw string) {
		if pw != "" {
			clearSavedPassword.Set(false)
		}
		invalidate()
	})

	refreshSystem := func() {
		if refreshingSystem.GetUntracked() {
			return
		}
		refreshVersion++
		mine := refreshVersion
		if refreshCancel != nil {
			refreshCancel()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		refreshCancel = cancel
		refreshingSystem.Set(true)
		router := netproxy.Default()
		go func() {
			defer cancel()
			changed := router.RefreshSystem(ctx)
			cx.Post(func() {
				if mine != refreshVersion {
					return
				}
				refreshingSystem.Set(false)
				if changed && saved.GetUntracked().Mode == config.ProxyModeSystem {
					if a.accounts != nil {
						go a.accounts.ApplyNetworkProxy()
					} else if a.matrix != nil {
						go a.matrix.ApplyNetworkProxy()
					}
				}
				if a.proxyRouteRev != nil {
					a.proxyRouteRev.Update(func(n uint64) uint64 { return n + 1 })
				}
				if changed && a.rev != nil {
					a.rev.Update(func(n uint64) uint64 { return n + 1 })
				}
			})
		}()
	}

	// Refresh detected OS/env proxy once when opening the form.
	cx.Post(refreshSystem)

	hasChanges := func() bool {
		base := saved.Get()
		curMode := mode.Get()
		if curMode != base.Mode {
			return true
		}
		if curMode != config.ProxyModeManual {
			return false
		}
		if scheme.Get() != base.Scheme {
			return true
		}
		if strings.TrimSpace(host.Get()) != base.Host {
			return true
		}
		basePort := ""
		if base.Port > 0 {
			basePort = strconv.Itoa(base.Port)
		}
		if strings.TrimSpace(port.Get()) != basePort {
			return true
		}
		if strings.TrimSpace(username.Get()) != base.Username {
			return true
		}
		if password.Get() != "" || clearSavedPassword.Get() {
			return true
		}
		return !slices.Equal(config.ParseBypassList(bypass.Get()), base.Bypass)
	}

	buildManualDraft := func(base config.ProxyPrefs) (config.ProxyPrefs, bool) {
		p := base.Clone()
		p.Mode = config.ProxyModeManual
		p.Scheme = scheme.GetUntracked()
		p.Host = strings.TrimSpace(host.GetUntracked())
		portStr := strings.TrimSpace(port.GetUntracked())
		portNum, err := strconv.Atoi(portStr)
		if err != nil {
			return config.ProxyPrefs{}, false
		}
		p.Port = portNum
		p.Username = strings.TrimSpace(username.GetUntracked())
		p.Bypass = config.ParseBypassList(bypass.GetUntracked())
		if err := p.Validate(); err != nil {
			return config.ProxyPrefs{}, false
		}
		return p, true
	}

	resolveTestPassword := func(base config.ProxyPrefs) (string, bool) {
		if pw := password.GetUntracked(); pw != "" {
			if strings.ContainsAny(pw, "\r\n") {
				return "", false
			}
			return pw, true
		}
		if clearSavedPassword.GetUntracked() || base.CredentialID == "" {
			return "", true
		}
		secrets := a.proxySecretStore()
		if secrets == nil {
			return "", false
		}
		pw, _, err := secrets.Get(base.CredentialID)
		if err != nil {
			return "", false
		}
		return pw, true
	}

	apply := func() {
		if testing.GetUntracked() {
			return
		}
		cancelTest()
		base := saved.GetUntracked()
		curMode := mode.GetUntracked()

		var next config.ProxyPrefs
		var activePassword string

		if curMode == config.ProxyModeManual {
			draft, ok := buildManualDraft(base)
			if !ok {
				statusKind.Set("invalid")
				return
			}
			if pw := password.GetUntracked(); pw != "" {
				secrets := a.proxySecretStore()
				if strings.ContainsAny(pw, "\r\n") || secrets == nil {
					statusKind.Set("credential")
					return
				}
				credID := draft.CredentialID
				if credID == "" {
					credID = config.ProxyCredentialID
				}
				if err := secrets.Set(credID, pw); err != nil {
					statusKind.Set("credential")
					return
				}
				draft.CredentialID = credID
				activePassword = pw
			} else if clearSavedPassword.GetUntracked() {
				if draft.CredentialID != "" {
					if secrets := a.proxySecretStore(); secrets != nil {
						_ = secrets.Delete(draft.CredentialID)
					}
					draft.CredentialID = ""
				}
			} else if draft.CredentialID != "" {
				secrets := a.proxySecretStore()
				if secrets == nil {
					statusKind.Set("credential")
					return
				}
				pw, _, err := secrets.Get(draft.CredentialID)
				if err != nil {
					statusKind.Set("credential")
					return
				}
				activePassword = pw
			}
			next = draft
		} else {
			// Preserve saved manual fields when switching to system or off so returning keeps them.
			next = base.Clone()
			next.Mode = curMode
			if next.Validate() != nil {
				next = config.ProxyPrefs{Mode: curMode}
			}
		}

		// Applied first, so that following the saved proxy finds it in place.
		a.applyProxy(next, activePassword)
		a.savePrefs(func(p *config.Preferences) { p.Proxy = next.Clone() })

		saved.Set(next.Clone())
		if next.Mode == config.ProxyModeManual {
			host.Set(next.Host)
			port.Set(strconv.Itoa(next.Port))
			username.Set(next.Username)
			bypass.Set(config.FormatBypassList(next.Bypass))
		}
		hasSavedPassword.Set(next.CredentialID != "")
		clearSavedPassword.Set(false)
		password.Set("")
		cx.Post(func() {
			statusKind.Set("applied")
			statusLatency.Set("")
		})
	}

	submitManual := func() {
		if !testing.GetUntracked() && hasChanges() {
			apply()
		}
	}

	runTest := func() {
		if testing.GetUntracked() {
			return
		}
		cancelTest()
		base := saved.GetUntracked()
		curMode := mode.GetUntracked()

		var testPrefs config.ProxyPrefs
		var testPassword string
		if curMode == config.ProxyModeManual {
			draft, ok := buildManualDraft(base)
			if !ok {
				statusKind.Set("invalid")
				return
			}
			pw, ok := resolveTestPassword(draft)
			if !ok {
				statusKind.Set("credential")
				return
			}
			testPrefs = draft
			testPassword = pw
		} else {
			testPrefs = config.ProxyPrefs{Mode: curMode}
		}

		explicitTarget := ""
		if targetURL != nil {
			explicitTarget = targetURL()
		}
		probeTarget := a.proxyTestTargetURL(explicitTarget)

		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		testCancel = cancel
		mine := testVersion
		testing.Set(true)
		statusKind.Set("")
		statusLatency.Set("")

		testFn := a.testProxyConnFn
		if testFn == nil {
			testFn = func(ctx context.Context, prefs config.ProxyPrefs, pw, target string) netproxy.TestResult {
				return netproxy.TestConnection(ctx, prefs, pw, target)
			}
		}

		go func() {
			defer cancel()
			res := testFn(ctx, testPrefs, testPassword, probeTarget)
			cx.Post(func() {
				if mine != testVersion {
					return
				}
				testing.Set(false)
				if res.OK {
					statusLatency.Set(formatProxyTestLatency(res.Latency))
					statusKind.Set("connected")
					return
				}
				switch res.ErrKind {
				case netproxy.TestErrInvalidConfig:
					statusKind.Set("invalid")
				case netproxy.TestErrProxyAuth:
					statusKind.Set("auth")
				case netproxy.TestErrProxyConnect:
					statusKind.Set("connect")
				case netproxy.TestErrTimeout:
					statusKind.Set("timeout")
				case netproxy.TestErrTLS:
					statusKind.Set("tls")
				default:
					statusKind.Set("unreachable")
				}
			})
		}()
	}

	selectMode := func(next config.ProxyMode) {
		if next == config.ProxyModeManual {
			if scheme.GetUntracked() == "" {
				scheme.Set(config.ProxySchemeHTTP)
			}
			if strings.TrimSpace(bypass.GetUntracked()) == "" && len(saved.GetUntracked().Bypass) == 0 {
				bypass.Set(config.FormatBypassList(config.DefaultProxyBypass()))
			}
		}
		mode.Set(next)
	}

	// shownMode is the mode the form shows. Where the system's proxy cannot
	// be read, following it connects directly, so it shows as off.
	shownMode := func() config.ProxyMode {
		if m := mode.Get(); m != config.ProxyModeSystem || systemProxyDetectable {
			return m
		}
		return config.ProxyModeOff
	}
	modeChoices := []config.ProxyMode{
		config.ProxyModeSystem,
		config.ProxyModeManual,
		config.ProxyModeOff,
	}
	if !systemProxyDetectable {
		modeChoices = modeChoices[1:]
	}
	modeItems := make([]core.Node, 0, len(modeChoices))
	for _, choice := range modeChoices {
		c := choice
		modeItems = append(modeItems, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return proxyModeLabel(cx, c) },
			func() bool { return shownMode() == c },
			func() { selectMode(c) },
		))
	}

	schemeChoices := []config.ProxyScheme{
		config.ProxySchemeHTTP,
		config.ProxySchemeHTTPS,
		config.ProxySchemeSOCKS5,
	}
	schemeItems := make([]core.Node, 0, len(schemeChoices))
	for _, choice := range schemeChoices {
		c := choice
		schemeItems = append(schemeItems, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return proxySchemeLabel(c) },
			func() bool { return scheme.Get() == c },
			func() { scheme.Set(c) },
		))
	}

	systemSummary := func() string {
		if a.proxyRouteRev != nil {
			_ = a.proxyRouteRev.Get()
		}
		explicit := ""
		if targetURL != nil {
			explicit = targetURL()
		}
		route := netproxy.Default().EffectiveSystemSummary(a.proxyTestTargetURL(explicit))
		return formatSystemProxySummary(cx, route)
	}

	systemRefreshSlot := core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			core.Show{
				When: refreshingSystem.Get,
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
				},
				Else: func(btnCx *core.Scope) core.Node {
					return withTestID(
						a.adwIconButtonFunc(btnCx, lucide.RefreshCw, func() string { return locales.NetworkProxyRefresh(btnCx) }, nil, refreshSystem),
						"network-proxy-refresh",
					)
				},
			},
		},
	}

	passwordSuffix := core.Show{
		When: func() bool {
			return hasSavedPassword.Get() && !clearSavedPassword.Get() && password.Get() == ""
		},
		Then: func(btnCx *core.Scope) core.Node {
			return withTestID(
				a.adwIconButtonFunc(btnCx, lucide.X, func() string { return locales.NetworkProxyClearPassword(btnCx) }, nil, func() {
					clearSavedPassword.Set(true)
				}),
				"network-proxy-clear-password",
			)
		},
	}

	statusText := func() string {
		if testing.Get() {
			return locales.NetworkProxyTesting(cx)
		}
		switch statusKind.Get() {
		case "applied":
			return locales.NetworkProxyApplied(cx)
		case "connected":
			return locales.NetworkProxyConnected(cx, statusLatency.Get())
		case "invalid":
			return locales.NetworkProxyErrInvalid(cx)
		case "auth":
			return locales.NetworkProxyErrAuth(cx)
		case "connect":
			return locales.NetworkProxyErrConnect(cx)
		case "timeout":
			return locales.NetworkProxyErrTimeout(cx)
		case "tls":
			return locales.NetworkProxyErrTLS(cx)
		case "unreachable":
			return locales.NetworkProxyErrUnreachable(cx)
		case "credential":
			return locales.NetworkProxyErrCredential(cx)
		default:
			return ""
		}
	}

	footer := core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            uiPt(8),
			MinHeight:      core.Pt(uiPt(34)),
			Padding:        edgesXY(uiPt(2), uiPt(2)),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
				},
				Children: []core.Node{
					core.Show{
						When: testing.Get,
						Then: func(*core.Scope) core.Node {
							return nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextSecondary }}
						},
					},
					core.Text{
						ContentFunc: statusText,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextSecondary
							if !testing.Get() {
								switch statusKind.Get() {
								case "applied", "connected":
									c = p.Success
								case "invalid", "auth", "connect", "timeout", "tls", "unreachable", "credential":
									c = p.Danger
								}
							}
							return core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								FontSize:   uiPt(12.5),
								Color:      c,
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), FlexShrink: core.NoShrink},
				Children: []core.Node{
					withTestID(
						a.adwCompactButtonDisabled(cx, func() string { return locales.NetworkProxyTest(cx) }, adwButtonFlat, testing.Get, runTest),
						"network-proxy-test",
					),
					withTestID(
						a.adwCompactButtonDisabled(cx, func() string { return locales.NetworkProxyApply(cx) }, adwButtonSuggested, func() bool {
							return testing.Get() || !hasChanges()
						}, apply),
						"network-proxy-apply",
					),
				},
			},
		},
	}

	var groupTitle func() string
	if showGroupTitle {
		groupTitle = func() string { return locales.NetworkProxyGroup(cx) }
	}

	return core.View{
		Style: core.Style{Gap: uiPt(10)},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, groupTitle, nil,
				core.View{
					Children: []core.Node{
						a.adwComboRowFunc(cx,
							func() string { return locales.NetworkProxyMode(cx) },
							func() string { return proxyModeLabel(cx, shownMode()) },
							nil,
							"network-proxy-mode",
							modeItems...,
						),
						core.Show{
							When: func() bool { return shownMode() == config.ProxyModeSystem },
							Then: func(sysCx *core.Scope) core.Node {
								return core.Group{
									hairline(a),
									withTestID(
										a.adwActionRowFunc(sysCx,
											func() string { return locales.NetworkProxyDetected(sysCx) },
											systemSummary,
											systemRefreshSlot,
											nil,
										),
										"network-proxy-system-row",
									),
								}
							},
						},
						core.Show{
							When: func() bool { return mode.Get() == config.ProxyModeManual },
							Then: func(manCx *core.Scope) core.Node {
								return core.Group{
									hairline(a),
									a.adwComboRowFunc(manCx,
										func() string { return locales.NetworkProxyScheme(manCx) },
										func() string { return proxySchemeLabel(scheme.Get()) },
										nil,
										"network-proxy-scheme",
										schemeItems...,
									),
									hairline(a),
									withTestID(
										a.adwEntryRowFunc(manCx,
											func() string { return locales.NetworkProxyHost(manCx) },
											func() string { return "127.0.0.1" },
											host,
											false,
											submitManual,
										),
										"network-proxy-host",
									),
									hairline(a),
									withTestID(
										a.adwEntryRowFunc(manCx,
											func() string { return locales.NetworkProxyPort(manCx) },
											func() string {
												if scheme.Get() == config.ProxySchemeSOCKS5 {
													return "1080"
												}
												return "7890"
											},
											port,
											false,
											submitManual,
										),
										"network-proxy-port",
									),
									hairline(a),
									withTestID(
										a.adwEntryRowFunc(manCx,
											func() string { return locales.NetworkProxyUsername(manCx) },
											func() string { return locales.TranslationOptionalPlaceholder(manCx) },
											username,
											false,
											submitManual,
										),
										"network-proxy-username",
									),
									hairline(a),
									withTestID(
										a.adwEntryRowWithSuffixFunc(manCx,
											func() string { return locales.NetworkProxyPassword(manCx) },
											func() string {
												if hasSavedPassword.Get() && !clearSavedPassword.Get() {
													return locales.NetworkProxyPasswordSaved(manCx)
												}
												return locales.TranslationOptionalPlaceholder(manCx)
											},
											password,
											true,
											submitManual,
											passwordSuffix,
										),
										"network-proxy-password",
									),
									hairline(a),
									withTestID(
										a.adwEntryRowFunc(manCx,
											func() string { return locales.NetworkProxyBypass(manCx) },
											func() string { return locales.NetworkProxyBypassPlaceholder(manCx) },
											bypass,
											false,
											submitManual,
										),
										"network-proxy-bypass",
									),
								}
							},
						},
					},
				},
			),
			footer,
		},
	}
}

func (a *App) applyProxy(next config.ProxyPrefs, activePassword string) {
	a.proxyApplied = next.Clone()
	netproxy.Default().Apply(next, activePassword)
	if a.accounts != nil {
		go a.accounts.ApplyNetworkProxy()
	} else if a.matrix != nil {
		go a.matrix.ApplyNetworkProxy()
	}
	if a.proxyRouteRev != nil {
		a.proxyRouteRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.rev != nil {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
}
