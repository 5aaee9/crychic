// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/conn"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/theme"
)

// serverInfoView holds the server page state. The expanded flags outlive a
// refresh, so reloading never collapses a list the user opened.
type serverInfoView struct {
	// serverName is the server shown, or "" for the account's own.
	serverName        string
	info              *core.Signal[*matrix.ServerInfo]
	loading           *core.Signal[bool]
	err               *core.Signal[string]
	specExpanded      *core.Signal[bool]
	featuresExpanded  *core.Signal[bool]
	endpointsExpanded *core.Signal[bool]
}

func newServerInfoView(cx *core.Scope) *serverInfoView {
	return &serverInfoView{
		info:              core.NewSignal[*matrix.ServerInfo](cx, nil),
		loading:           core.NewSignal(cx, false),
		err:               core.NewSignal(cx, ""),
		specExpanded:      core.NewSignal(cx, false),
		featuresExpanded:  core.NewSignal(cx, false),
		endpointsExpanded: core.NewSignal(cx, false),
	}
}

// reset points the view at another server and forgets the previous one.
func (v *serverInfoView) reset(serverName string) {
	v.serverName = serverName
	v.info.Set(nil)
	v.err.Set("")
	v.loading.Set(false)
	v.specExpanded.Set(false)
	v.featuresExpanded.Set(false)
	v.endpointsExpanded.Set(false)
}

func (a *App) fetchServerInfo(ctx context.Context, svc *matrix.Service, serverName string) (matrix.ServerInfo, error) {
	if a.fetchServerInfoFn != nil {
		return a.fetchServerInfoFn(ctx, serverName)
	}
	if svc == nil {
		return matrix.ServerInfo{}, mxerr.ErrClientUnavailable
	}
	if serverName == "" {
		return svc.FetchServerInfo(ctx)
	}
	return svc.FetchRemoteServerInfo(ctx, serverName)
}

// refreshServerInfo reloads the page in the background and keeps the
// previous details on screen until the new ones arrive.
func (a *App) refreshServerInfo(cx *core.Scope, v *serverInfoView) {
	if v.loading.GetUntracked() {
		return
	}
	v.loading.Set(true)
	serverName := v.serverName
	svc := a.matrix
	go func() {
		info, err := a.fetchServerInfo(context.Background(), svc, serverName)
		cx.Post(func() {
			if v.serverName != serverName {
				return
			}
			v.loading.Set(false)
			if err != nil {
				v.err.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			v.err.Set("")
			v.info.Set(&info)
		})
	}()
}

// Bindings may run once more while reset removes the details from the page.
func (v *serverInfoView) current() *matrix.ServerInfo {
	if info := v.info.Get(); info != nil {
		return info
	}
	return &matrix.ServerInfo{}
}

func (v *serverInfoView) local() bool {
	info := v.info.Get()
	return info != nil && !info.Remote
}

func (a *App) serverInfoPage(cx *core.Scope, v *serverInfoView) core.Node {
	ready := core.NewMemo(cx, func() bool { return v.info.Get() != nil })
	showSpinner := delayedIndicator(cx, func() bool {
		return !ready.Get() && v.err.Get() == ""
	})
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}},
		Children: []core.Node{
			core.Show{
				When: ready.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: uiPt(18)},
						Children: []core.Node{
							a.serverFindingsGroup(cx, v),
							a.serverOverviewGroup(cx, v),
							a.serverAuthGroup(cx, v),
							a.serverSupportGroup(cx, v),
							a.serverRTCGroup(cx, v),
							core.Show{
								When: v.local,
								Then: func(cx *core.Scope) core.Node { return a.serverCapabilitiesGroup(cx, v) },
							},
							a.serverProtocolGroup(cx, v),
							a.serverEndpointsGroup(cx, v),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return !ready.Get() && v.err.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: v.err.Get,
						Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorDanger},
					}
				},
			},
			core.Show{
				When: showSpinner,
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }},
						},
					}
				},
			},
		},
	}
}

// Keep the optional row and its divider in the preceding FormSection slot.
func (a *App) serverRowWithExtra(row core.Node, when func() bool, extra func(*core.Scope) core.Node) core.Node {
	return core.View{Children: []core.Node{
		row,
		core.Show{
			When: when,
			Then: func(cx *core.Scope) core.Node { return core.Group{a.adwHairline(), extra(cx)} },
		},
	}}
}

// serverFindingsGroup lists what the server's answers suggest will be
// missing or unreliable, one row per affected feature. A healthy server
// shows nothing, since the groups below already describe it.
func (a *App) serverFindingsGroup(cx *core.Scope, v *serverInfoView) core.Node {
	type issue struct {
		first    matrix.ServerFinding
		detail   string
		endpoint matrix.ServerEndpoint
	}
	issues := core.NewMemoFunc(cx, func() []issue {
		info := v.current()
		findings := matrix.DiagnoseServer(info)
		var rows []issue
		for len(findings) > 0 {
			first := findings[0]
			var causes []string
			for len(findings) > 0 && findings[0].Feature == first.Feature && findings[0].Severity == first.Severity {
				causes = append(causes, serverFindingCause(cx, findings[0].Cause))
				findings = findings[1:]
			}
			row := issue{first: first, detail: strings.Join(causes, "\n")}
			if first.Endpoint >= 0 {
				row.endpoint = info.Endpoints[first.Endpoint]
			}
			rows = append(rows, row)
		}
		return rows
	}, slices.Equal)
	row := func(cx *core.Scope, item func() issue, index func() int) core.Node {
		first := item().first
		var suffix core.Node
		var onPress func()
		if first.Endpoint >= 0 {
			suffix, onPress = a.serverSourceAction(func() matrix.ServerEndpoint { return item().endpoint })
		}
		icon, color := lucide.TriangleAlert(), theme.ColorWarning
		if first.Severity == matrix.ServerFindingUnavailable {
			icon, color = lucide.CircleAlert(), theme.ColorDanger
		}
		prefix := core.Icon{
			SVG:   icon,
			Style: core.Style{FontSize: uiPt(17), Color: color, FlexShrink: core.NoShrink},
		}
		return core.Group{
			core.Show{
				When: func() bool { return index() > 0 },
				Then: func(*core.Scope) core.Node { return a.adwHairline() },
			},
			a.adwActionRowWithPrefixFunc(cx, prefix,
				func() string { return serverFindingTitle(cx, first) },
				func() string { return item().detail }, suffix, onPress),
		}
	}
	return core.Show{
		When: func() bool { return len(issues.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupFindings(cx) }, nil,
				core.Each(issues.Get, func(i issue) matrix.ServerFinding { return i.first }, row))
		},
	}
}

func serverFindingTitle(cx *core.Scope, f matrix.ServerFinding) string {
	switch f.Feature {
	case matrix.ServerFeatureCalls:
		if f.Severity == matrix.ServerFindingUnavailable {
			return locales.SettingsServerFindingCallsUnavailable(cx)
		}
		return locales.SettingsServerFindingCallsDegraded(cx)
	case matrix.ServerFeatureSync:
		return locales.SettingsServerFindingSyncDegraded(cx)
	}
	return ""
}

func serverFindingCause(cx *core.Scope, c matrix.ServerFindingCause) string {
	switch c {
	case matrix.CauseNoCallSignaling:
		return locales.SettingsServerCauseNoCallSignaling(cx)
	case matrix.CauseNoCallMedia:
		return locales.SettingsServerCauseNoCallMedia(cx)
	case matrix.CauseNoStickyEvents:
		return locales.SettingsServerCauseNoStickyEvents(cx)
	case matrix.CauseNoDelayedEvents:
		return locales.SettingsServerCauseNoDelayedEvents(cx)
	case matrix.CauseNoSlidingSync:
		return locales.SettingsServerCauseNoSlidingSync(cx)
	}
	return ""
}

func (a *App) serverOverviewGroup(cx *core.Scope, v *serverInfoView) core.Node {
	serverName := func() string { return v.current().ServerName }
	homeserver := func() string { return v.current().HomeserverURL }
	software := func() string {
		sw := v.current().Software
		if sw == nil {
			return locales.SettingsServerUnknown(cx)
		}
		return strings.TrimSpace(sw.Name + " " + sw.Version)
	}
	federationHost := func() string {
		if host := v.current().FederationHost; host != "" {
			return host
		}
		return locales.SettingsServerUnknown(cx)
	}
	identityServer := func() string {
		discovery := v.current().Discovery
		switch {
		case discovery == nil:
			return locales.SettingsServerUnknown(cx)
		case discovery.IdentityServer == "":
			return locales.SettingsServerNone(cx)
		}
		return discovery.IdentityServer
	}
	connection := func() string {
		a.observeService()
		switch a.matrix.Conn().HomeserverConnectionStatus(homeserver()) {
		case conn.HomeserverPlainHTTP:
			return locales.SettingsServerConnectionPlain(cx)
		case conn.HomeserverTLSUnconfirmed:
			return locales.SettingsServerCertificatePending(cx)
		case conn.HomeserverTLSVerified:
			return locales.SettingsServerConnectionEncrypted(cx)
		case conn.HomeserverTLSCertificateError:
			return locales.SettingsServerCertificateError(cx)
		default:
			return locales.SettingsServerUnknown(cx)
		}
	}
	hostRow := a.adwMonoActionRowFunc(cx,
		func() string { return locales.SettingsHomeserver(cx) }, homeserver,
		a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsCopyHomeserver(cx) }, nil, func() {
			cx.SetClipboard(homeserver())
			a.showToast(locales.SettingsCopiedHomeserver(cx))
		}), nil,
	)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupOverview(cx) }, nil,
		a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsServerName(cx) }, serverName,
			a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsServerCopyName(cx) }, nil, func() {
				cx.SetClipboard(serverName())
				a.showToast(locales.SettingsServerCopiedName(cx))
			}), nil,
		),
		a.serverRowWithExtra(hostRow, v.local, func(cx *core.Scope) core.Node {
			return a.adwActionRowFunc(cx, func() string { return locales.SettingsServerConnection(cx) }, connection, nil, nil)
		}),
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerFederationHost(cx) }, federationHost, nil, nil),
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerSoftware(cx) }, software, nil, nil),
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerIdentityServer(cx) }, identityServer, nil, nil),
	)
}

func (a *App) serverProtocolGroup(cx *core.Scope, v *serverInfoView) core.Node {
	specSummary := func() string {
		versions := v.current().Versions
		if versions == nil {
			return locales.SettingsServerUnknown(cx)
		}
		if len(versions.Spec) == 0 {
			return locales.SettingsServerNone(cx)
		}
		return versions.Spec[0]
	}
	featureSummary := func() string {
		versions := v.current().Versions
		if versions == nil {
			return locales.SettingsServerUnknown(cx)
		}
		return locales.SettingsServerFeatureCount(cx, len(versions.UnstableFeatures))
	}
	spec := func() []string {
		if versions := v.current().Versions; versions != nil {
			return versions.Spec
		}
		return nil
	}
	features := func() []string {
		if versions := v.current().Versions; versions != nil {
			return versions.UnstableFeatures
		}
		return nil
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupProtocol(cx) }, nil,
		a.serverExpanderRow(func() string { return locales.SettingsServerSpecVersions(cx) }, specSummary,
			func() bool { return len(spec()) > 1 }, func() string { return strings.Join(spec(), ", ") }, v.specExpanded),
		a.serverExpanderRow(func() string { return locales.SettingsServerUnstableFeatures(cx) }, featureSummary,
			func() bool { return len(features()) > 0 }, func() string { return strings.Join(features(), "\n") }, v.featuresExpanded),
	)
}

func (a *App) serverToggleRow(cx *core.Scope, title, summary func() string, expanded *core.Signal[bool]) core.Node {
	return a.adwActionRowFunc(cx, title, summary,
		adwRowTrailingIcon(core.Icon{
			SVGFunc: func() *core.SVG {
				if expanded.Get() {
					return lucide.ChevronUp()
				}
				return lucide.ChevronDown()
			},
			Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextMuted},
		}),
		func() { expanded.Set(!expanded.GetUntracked()) },
	)
}

func (a *App) serverExpanderRow(title, summary func() string, expandable func() bool, body func() string, expanded *core.Signal[bool]) core.Node {
	return core.Show{
		When: expandable,
		Then: func(cx *core.Scope) core.Node {
			row := a.serverToggleRow(cx, title, summary, expanded)
			return a.serverRowWithExtra(row, expanded.Get, func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(10))},
					Children: []core.Node{core.Text{
						ContentFunc: body,
						Selectable:  core.SelectableOn,
						Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted},
						StyleFunc:   func() core.Style { return core.Style{FontFamily: a.effectiveMonoFontFamily()} },
					}},
				}
			})
		},
		Else: func(cx *core.Scope) core.Node { return a.adwActionRowFunc(cx, title, summary, nil, nil) },
	}
}

// serverValueRow renders a row with a short value trailing the title.
func (a *App) serverValueRow(cx *core.Scope, title, value func() string) core.Node {
	return a.adwActionRowFunc(cx, title, nil, core.Text{
		ContentFunc: value,
		MaxLines:    1,
		Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary, FlexShrink: core.NoShrink},
	}, nil)
}

func (a *App) serverCapabilitiesGroup(cx *core.Scope, v *serverInfoView) core.Node {
	allowed := func(get func(*matrix.ServerCapabilityInfo) bool) func() string {
		return func() string {
			caps := v.current().Capabilities
			if caps == nil {
				return locales.SettingsServerUnknown(cx)
			}
			if get(caps) {
				return locales.SettingsServerAllowed(cx)
			}
			return locales.SettingsServerNotAllowed(cx)
		}
	}
	forget := func() string {
		caps := v.current().Capabilities
		if caps == nil {
			return locales.SettingsServerUnknown(cx)
		}
		if caps.ForgetForcedUponLeave {
			return locales.SettingsServerEnabled(cx)
		}
		return locales.SettingsServerDisabled(cx)
	}
	defaultVersion := func() string {
		caps := v.current().Capabilities
		if caps == nil {
			return locales.SettingsServerUnknown(cx)
		}
		if caps.DefaultRoomVersion == "" {
			return locales.SettingsServerNone(cx)
		}
		return caps.DefaultRoomVersion
	}
	uploadLimit := func() string {
		if caps := v.current().Capabilities; caps != nil && caps.UploadSizeLimit > 0 {
			return formatByteSize(caps.UploadSizeLimit)
		}
		return locales.SettingsServerUnknown(cx)
	}
	type versionLists struct{ stable, unstable string }
	versions := core.NewMemo(cx, func() versionLists {
		caps := v.current().Capabilities
		if caps == nil {
			return versionLists{stable: locales.SettingsServerUnknown(cx)}
		}
		var stable, unstable []string
		for _, rv := range caps.RoomVersions {
			if rv.Stable {
				stable = append(stable, rv.Version)
			} else {
				unstable = append(unstable, rv.Version)
			}
		}
		lists := versionLists{stable: strings.Join(stable, ", "), unstable: strings.Join(unstable, ", ")}
		if lists.stable == "" {
			lists.stable = locales.SettingsServerNone(cx)
		}
		return lists
	})
	stableRow := a.adwActionRowFunc(cx, func() string { return locales.SettingsServerStableRoomVersions(cx) },
		func() string { return versions.Get().stable }, nil, nil)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupCapabilities(cx) }, nil,
		a.serverValueRow(cx, func() string { return locales.SettingsServerDefaultRoomVersion(cx) }, defaultVersion),
		a.serverRowWithExtra(stableRow, func() bool { return versions.Get().unstable != "" }, func(cx *core.Scope) core.Node {
			return a.adwActionRowFunc(cx, func() string { return locales.SettingsServerUnstableRoomVersions(cx) },
				func() string { return versions.Get().unstable }, nil, nil)
		}),
		a.serverValueRow(cx, func() string { return locales.SettingsServerUploadLimit(cx) }, uploadLimit),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangePassword(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.ChangePassword })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeDisplayName(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.SetDisplayName })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeAvatar(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.SetAvatar })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeThreePID(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.ThreePIDChanges })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerAutoForgetOnLeave(cx) }, forget),
	)
}

func (a *App) serverRTCGroup(cx *core.Scope, v *serverInfoView) core.Node {
	status := func(known, enabled bool) string {
		if !known {
			return locales.SettingsServerUnknown(cx)
		}
		if enabled {
			return locales.SettingsServerEnabled(cx)
		}
		return locales.SettingsServerNotAdvertised(cx)
	}
	signaling := func() string {
		info := v.current()
		if info.Versions == nil {
			return locales.SettingsServerUnknown(cx)
		}
		switch info.RTC.Support.API {
		case calls.RTCStable:
			return locales.SettingsServerStandard(cx)
		case calls.RTCUnstable:
			return locales.SettingsServerExperimental(cx)
		default:
			return locales.SettingsServerNotAdvertised(cx)
		}
	}
	sticky := func() string {
		info := v.current()
		return status(info.Versions != nil, !slices.Contains(info.RTC.Support.Missing, calls.RTCFeatureStickyEvents))
	}
	delayed := func() string {
		info := v.current()
		return status(info.Capabilities != nil && info.Versions != nil, info.RTC.Support.Delayed.Available())
	}
	media := func() string {
		rtc := v.current().RTC
		if !rtc.MediaChecked {
			return locales.SettingsServerUnknown(cx)
		}
		if len(rtc.Media) == 0 {
			return locales.SettingsServerNone(cx)
		}
		return locales.SettingsServerDiscovered(cx)
	}
	stickyRow := a.serverValueRow(cx, func() string { return locales.DetailsStickyEvents(cx) }, sticky)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupCalls(cx) }, nil,
		a.serverValueRow(cx, func() string { return locales.SettingsServerSignaling(cx) }, signaling),
		a.serverRowWithExtra(stickyRow, v.local, func(cx *core.Scope) core.Node {
			delayedRow := a.serverValueRow(cx, func() string { return locales.SettingsServerDelayed(cx) }, delayed)
			return a.serverRowWithExtra(delayedRow, func() bool { return v.current().RTC.Support.API != calls.RTCUnsupported }, func(cx *core.Scope) core.Node {
				return a.serverValueRow(cx, func() string { return locales.SettingsServerCallMedia(cx) }, media)
			})
		}),
	)
}

func (a *App) serverAuthGroup(cx *core.Scope, v *serverInfoView) core.Node {
	methods := func() string {
		auth := v.current().Auth
		if auth == nil {
			return locales.SettingsServerUnknown(cx)
		}
		var names []string
		if auth.OAuth {
			names = append(names, locales.SettingsServerLoginOAuth(cx))
		}
		if auth.SSO {
			names = append(names, locales.SettingsServerLoginSSO(cx))
		}
		if auth.Password {
			names = append(names, locales.SettingsServerLoginPassword(cx))
		}
		if len(names) == 0 {
			return locales.SettingsServerNone(cx)
		}
		return strings.Join(names, " · ")
	}
	manageURL := func() string {
		if auth := v.current().Auth; auth != nil {
			return auth.AccountManagementURL
		}
		return ""
	}
	login := a.adwActionRowFunc(cx, func() string { return locales.SettingsServerLoginMethods(cx) }, methods, nil, nil)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupAuth(cx) }, nil,
		a.serverRowWithExtra(login, func() bool { return manageURL() != "" }, func(cx *core.Scope) core.Node {
			return a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerManageAccount(cx) },
				manageURL, a.adwExternalLinkIcon(), func() { cx.OpenURL(manageURL(), nil) })
		}),
	)
}

func serverContactRoleLabel(cx *core.Scope, role string) string {
	switch role {
	case matrix.ServerContactRoleAdmin:
		return locales.SettingsServerRoleAdmin(cx)
	case matrix.ServerContactRoleSecurity:
		return locales.SettingsServerRoleSecurity(cx)
	}
	return role
}

func (a *App) serverSupportGroup(cx *core.Scope, v *serverInfoView) core.Node {
	// A contact can have two actions, and the document may repeat a contact.
	type entry struct {
		index       int
		role        string
		user        id.UserID
		email, page string
	}
	entries := func() []entry {
		var rows []entry
		if support := v.current().Support; support != nil {
			for _, c := range support.Contacts {
				if c.MatrixID != "" {
					rows = append(rows, entry{index: len(rows), role: c.Role, user: c.MatrixID})
				}
				if c.Email != "" {
					rows = append(rows, entry{index: len(rows), role: c.Role, email: c.Email})
				}
			}
			if support.SupportPage != "" {
				rows = append(rows, entry{index: len(rows), page: support.SupportPage})
			}
		}
		return rows
	}
	items := core.NewMemoFunc(cx, entries, slices.Equal)
	row := func(cx *core.Scope, item func() entry, _ func() int) core.Node {
		e := item()
		label := func() string { return serverContactRoleLabel(cx, e.role) }
		var action core.Node
		switch {
		case e.user != "":
			action = a.adwActionRowFunc(cx, label, nil,
				a.adwUserPill(cx, adwUserPillOptions{
					UserID: func() id.UserID { return e.user },
					RoomID: func() id.RoomID { return "" },
					TestID: "server-contact-pill",
				}), nil)
		case e.email != "":
			action = a.adwMonoActionRowFunc(cx, label, func() string { return e.email },
				adwRowTrailingIcon(core.Icon{
					SVG:   lucide.Mail(),
					Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
				}),
				func() { cx.OpenURL("mailto:"+e.email, nil) })
		default:
			action = a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerSupportPage(cx) },
				func() string { return e.page }, a.adwExternalLinkIcon(), func() { cx.OpenURL(e.page, nil) })
		}
		if e.index == 0 {
			return action
		}
		return core.Group{a.adwHairline(), action}
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupSupport(cx) }, nil,
		core.Show{
			When: func() bool { return len(items.Get()) > 0 },
			Then: func(*core.Scope) core.Node { return core.Each(items.Get, func(e entry) entry { return e }, row) },
			Else: func(cx *core.Scope) core.Node {
				return a.serverValueRow(cx, func() string { return locales.SettingsServerContacts(cx) }, func() string {
					if v.current().Support == nil {
						return locales.SettingsServerUnknown(cx)
					}
					return locales.SettingsServerNone(cx)
				})
			},
		},
	)
}

func (a *App) serverSourceAction(endpoint func() matrix.ServerEndpoint) (core.Node, func()) {
	suffix := adwRowTrailingIcon(core.Icon{
		SVG:   lucide.ChevronRight(),
		Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
	})
	return suffix, func() {
		e := endpoint()
		a.openSource(e.Path, cmp.Or(e.Body, e.Err))
	}
}

func (a *App) serverEndpointsGroup(cx *core.Scope, v *serverInfoView) core.Node {
	type endpointKey struct {
		path    string
		canOpen bool
	}
	key := func(e matrix.ServerEndpoint) endpointKey {
		return endpointKey{path: e.Path, canOpen: e.Body != "" || e.Err != ""}
	}
	endpoints := func() []matrix.ServerEndpoint {
		if !v.endpointsExpanded.Get() {
			return nil
		}
		return v.current().Endpoints
	}
	row := func(cx *core.Scope, item func() matrix.ServerEndpoint, _ func() int) core.Node {
		var suffix core.Node
		var onPress func()
		if key(item()).canOpen {
			suffix, onPress = a.serverSourceAction(item)
		}
		return core.Group{
			a.adwHairline(),
			a.adwMonoActionRowFunc(cx, func() string { return item().Path },
				func() string { return serverEndpointStatus(item()) }, suffix, onPress),
		}
	}
	return core.Show{
		When: func() bool { return len(v.current().Endpoints) > 0 },
		Then: func(cx *core.Scope) core.Node {
			count := func() string { return locales.SettingsServerEndpointCount(cx, len(v.current().Endpoints)) }
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupEndpoints(cx) }, nil,
				core.View{Children: []core.Node{
					a.serverToggleRow(cx, count, nil, v.endpointsExpanded),
					core.Each(endpoints, key, row),
				}},
			)
		},
	}
}

func serverEndpointStatus(e matrix.ServerEndpoint) string {
	switch {
	case e.Status == 0:
		return e.Err
	case e.Err == "":
		return strconv.Itoa(e.Status)
	}
	return strconv.Itoa(e.Status) + " · " + e.Err
}
