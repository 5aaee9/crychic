// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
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

func accountHomeserverURL(st *state.Store) string { return st.Account.HomeserverURL }

func (a *App) effectiveProxyRoute() netproxy.EffectiveRoute {
	if a.proxyRouteRev != nil {
		_ = a.proxyRouteRev.Get()
	}
	if a.proxyPrefs != nil {
		_ = a.proxyPrefs.Get()
	}
	if a.matrix != nil {
		a.observeAccountState()
		return a.matrix.EffectiveProxyRoute()
	}
	return netproxy.Default().EffectiveRoute(readAccount(a, accountHomeserverURL))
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
	if raw == "" {
		raw = strings.TrimSpace(readAccount(a, accountHomeserverURL))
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

func (a *App) loginProxyDialog(cx *core.Scope, onClosed func()) core.Node {
	// Reopening during exit reuses the popup, but must discard the previous credential draft.
	formRev := core.NewSignal(cx, uint64(0))
	core.Watch(cx, a.loginProxyOpen.Get, func(open bool) {
		if open {
			formRev.Update(func(n uint64) uint64 { return n + 1 })
		}
	})
	return a.adwPopup(cx, adwPopupSpec{
		Open:     a.loginProxyOpen.Get,
		OnClosed: onClosed,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.loginProxyOpen.Set(open)
		},
		TitleFunc: func() string { return locales.NetworkProxyGroup(cx) },
		Width:     uiPt(480),
		Height:    uiPt(520),
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(14), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = formRev.Get()
								return a.proxySettingsForm(cx, a.loginProxyTarget.GetUntracked, false)
							}),
						},
					},
				},
			},
		},
	})
}

type proxyRequest struct {
	prefs         config.ProxyPrefs
	password      string
	clearPassword bool
}

// Testing a draft can read a saved password, but only Apply may change it.
func (r proxyRequest) resolvePassword(store secretstore.Store, save bool) (proxyRequest, error) {
	if r.prefs.Mode != config.ProxyModeManual {
		return r, nil
	}
	if strings.ContainsAny(r.password, "\r\n") {
		return proxyRequest{}, errors.New("invalid proxy password")
	}
	if !save && (r.password != "" || r.clearPassword) {
		return r, nil
	}
	if r.password == "" && r.prefs.CredentialID == "" {
		return r, nil
	}
	if store == nil {
		return proxyRequest{}, errors.New("proxy credential store unavailable")
	}
	var err error
	switch {
	case r.password != "":
		if r.prefs.CredentialID == "" {
			r.prefs.CredentialID = config.ProxyCredentialID
		}
		err = store.Set(r.prefs.CredentialID, r.password)
	case r.clearPassword:
		err = store.Delete(r.prefs.CredentialID)
		r.prefs.CredentialID = ""
	default:
		r.password, _, err = store.Get(r.prefs.CredentialID)
	}
	return r, err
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

	testOp := newScopedOp(cx)
	saving := a.proxySaving
	busy := func() bool { return testing.Get() || saving.Get() }
	invalidate := func() {
		testOp.Cancel()
		testing.Set(false)
		statusKind.Set("")
		statusLatency.Set("")
	}

	type proxyDraft struct {
		mode                                   config.ProxyMode
		scheme                                 config.ProxyScheme
		host, port, username, password, bypass string
		clearSavedPassword                     bool
	}
	readDraft := func() proxyDraft {
		return proxyDraft{
			mode: mode.Get(), scheme: scheme.Get(), host: host.Get(), port: port.Get(),
			username: username.Get(), password: password.Get(), bypass: bypass.Get(), clearSavedPassword: clearSavedPassword.Get(),
		}
	}
	core.Watch(cx, readDraft, func(d proxyDraft) {
		if d.password != "" {
			clearSavedPassword.Set(false)
		}
		invalidate()
	})

	refreshSystem := func() {
		router := netproxy.Default()
		runScopedOpResult(cx, scopedOpResultOptions[bool]{
			Busy:            refreshingSystem,
			Timeout:         3 * time.Second,
			CancelOnDispose: true,
			Work:            func(ctx context.Context) (bool, error) { return router.RefreshSystem(ctx), nil },
			OnDone: func(changed bool, _ error) {
				if changed && saved.GetUntracked().Mode == config.ProxyModeSystem {
					a.reconnectForProxy()
				}
				if a.proxyRouteRev != nil {
					a.proxyRouteRev.Update(func(n uint64) uint64 { return n + 1 })
				}
				if changed {
					a.notifyServiceChanged()
				}
			},
		})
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

	setSaved := func(next config.ProxyPrefs, updateDraft bool) {
		saved.Set(next.Clone())
		hasSavedPassword.Set(next.CredentialID != "")
		if !updateDraft {
			return
		}
		mode.Set(next.Mode)
		if next.Mode == config.ProxyModeManual {
			scheme.Set(next.Scheme)
			host.Set(next.Host)
			port.Set(strconv.Itoa(next.Port))
			username.Set(next.Username)
			bypass.Set(config.FormatBypassList(next.Bypass))
		}
		clearSavedPassword.Set(false)
		password.Set("")
	}
	// A save started in another form can finish after this one opens.
	if a.proxyPrefs != nil {
		core.WatchFunc(cx, a.proxyPrefs.Get, config.ProxyPrefs.Equal, func(next config.ProxyPrefs) {
			if !next.Equal(saved.GetUntracked()) {
				setSaved(next, !hasChanges())
			}
		})
	}

	request := func(d proxyDraft) (proxyRequest, bool) {
		if d.mode != config.ProxyModeManual {
			return proxyRequest{prefs: config.ProxyPrefs{Mode: d.mode}}, true
		}
		p := saved.GetUntracked().Clone()
		p.Mode = d.mode
		p.Scheme = d.scheme
		p.Host = strings.TrimSpace(d.host)
		portNum, err := strconv.Atoi(strings.TrimSpace(d.port))
		p.Port = portNum
		p.Username = strings.TrimSpace(d.username)
		p.Bypass = config.ParseBypassList(d.bypass)
		if err != nil || p.Validate() != nil {
			statusKind.Set("invalid")
			return proxyRequest{}, false
		}
		return proxyRequest{prefs: p, password: d.password, clearPassword: d.clearSavedPassword}, true
	}

	apply := func() {
		if cx.Disposed() || testing.GetUntracked() || saving.GetUntracked() {
			return
		}
		draft := core.Untracked(cx, readDraft)
		req, ok := request(draft)
		if !ok {
			return
		}
		if draft.mode != config.ProxyModeManual {
			// Preserve manual fields when switching to system or off.
			base := saved.GetUntracked().Clone()
			base.Mode = draft.mode
			if base.Validate() == nil {
				req.prefs = base
			}
		}
		secrets := a.proxySecretStore()
		if runScopedOpResult(a.chatRootScope(), scopedOpResultOptions[proxyRequest]{
			Work: func(context.Context) (proxyRequest, error) { return req.resolvePassword(secrets, true) },
			OnDone: func(res proxyRequest, err error) {
				defer saving.Set(false)
				if err != nil {
					if !cx.Disposed() && core.Untracked(cx, readDraft) == draft {
						statusKind.Set("credential")
					}
					return
				}
				next := res.prefs
				// Apply first so the preference watcher sees the new route in place.
				a.applyProxy(next, res.password)
				a.savePrefs(func(p *config.Preferences) { p.Proxy = next.Clone() })
				if cx.Disposed() {
					return
				}
				unchanged := core.Untracked(cx, readDraft) == draft
				setSaved(next, unchanged)
				if !unchanged {
					return
				}
				applied := core.Untracked(cx, readDraft)
				cx.Post(func() {
					if !busy() && core.Untracked(cx, readDraft) == applied {
						statusKind.Set("applied")
						statusLatency.Set("")
					}
				})
			},
		}) {
			saving.Set(true)
			statusKind.Set("")
		}
	}

	submitManual := func() {
		if hasChanges() {
			apply()
		}
	}

	runTest := func() {
		if cx.Disposed() || testing.GetUntracked() || saving.GetUntracked() {
			return
		}
		req, ok := request(core.Untracked(cx, readDraft))
		if !ok {
			return
		}
		explicitTarget := ""
		if targetURL != nil {
			explicitTarget = targetURL()
		}
		probeTarget := a.proxyTestTargetURL(explicitTarget)

		testing.Set(true)
		statusKind.Set("")
		statusLatency.Set("")
		secrets := a.proxySecretStore()
		testFn := a.testProxyConnFn
		sameAccount := a.sameMatrix(a.matrix)
		startScopedOp(testOp, 12*time.Second, func(ctx context.Context) (netproxy.TestResult, error) {
			resolved, err := req.resolvePassword(secrets, false)
			if err != nil {
				return netproxy.TestResult{}, err
			}
			if err := ctx.Err(); err != nil {
				return netproxy.TestResult{}, err
			}
			if testFn != nil {
				return testFn(ctx, resolved.prefs, resolved.password, probeTarget), nil
			}
			return netproxy.TestConnection(ctx, resolved.prefs, resolved.password, probeTarget), nil
		}, func(res netproxy.TestResult, err error) {
			testing.Set(false)
			if !sameAccount() {
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				statusKind.Set("timeout")
				return
			}
			if err != nil {
				statusKind.Set("credential")
				return
			}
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
						a.adwCompactButtonDisabled(cx, func() string { return locales.NetworkProxyTest(cx) }, adwButtonFlat, busy, runTest),
						"network-proxy-test",
					),
					withTestID(
						a.adwCompactButtonDisabled(cx, func() string { return locales.NetworkProxyApply(cx) }, adwButtonSuggested, func() bool {
							return busy() || !hasChanges()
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

func (a *App) reconnectForProxy() {
	var apply func()
	if a.accounts != nil {
		apply = a.accounts.ApplyNetworkProxy
	} else if a.matrix != nil {
		apply = a.matrix.ApplyNetworkProxy
	} else {
		return
	}
	a.runRootOp(scopedOpOptions{Work: func(context.Context) error {
		apply()
		return nil
	}})
}

func (a *App) applyProxy(next config.ProxyPrefs, activePassword string) {
	a.proxyApplied = next.Clone()
	netproxy.Default().Apply(next, activePassword)
	a.reconnectForProxy()
	if a.proxyRouteRev != nil {
		a.proxyRouteRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	a.notifyServiceChanged()
}
