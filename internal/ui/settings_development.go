// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/netfault"
)

var logLevelChoices = []zerolog.Level{zerolog.TraceLevel, zerolog.DebugLevel, zerolog.InfoLevel, zerolog.WarnLevel, zerolog.ErrorLevel}

// developmentSettingsModified reports whether any setting on the Development
// page differs from its default.
func (s *settingsState) developmentSettingsModified() bool {
	a := s.app
	defaults := config.DefaultPreferences()
	if a.showProperties != nil && a.showProperties.Get() != defaults.ShowProperties {
		return true
	}
	if a.logLevel != nil && a.logLevel.Get() != zerolog.InfoLevel {
		return true
	}
	if a.netFault != nil && !a.netFault.Get().Off() {
		return true
	}
	if desktop.MouseAsTouch(s.cx) {
		return true
	}
	if a.memoryLimitEnabled != nil && a.memoryLimitEnabled.Get() != defaults.MemoryLimitEnabled {
		return true
	}
	if a.memoryLimitMB != nil && a.memoryLimitMB.Get() != defaults.MemoryLimitMB {
		return true
	}
	if a.memoryCacheMB != nil && a.memoryCacheMB.Get() != defaults.MemoryCacheMB {
		return true
	}
	if a.memoryCacheItems != nil && a.memoryCacheItems.Get() != defaults.MemoryCacheItems {
		return true
	}
	return false
}

// resetDevelopmentSettings restores every development setting to its default.
func (a *App) resetDevelopmentSettings() {
	defaults := config.DefaultPreferences()
	a.setShowProperties(defaults.ShowProperties)
	a.applyLogLevel(zerolog.InfoLevel)
	a.savePrefs(func(p *config.Preferences) { p.LogLevel = "" })
	a.setNetFault(netfault.Config{})
	if root := a.chatRootScope(); root != nil {
		desktop.SetMouseAsTouch(root, false)
	}
	a.setMemoryLimitEnabled(defaults.MemoryLimitEnabled)
	a.setMemoryLimitMB(defaults.MemoryLimitMB)
	a.setMediaMemory(defaults.MemoryCacheMB, defaults.MemoryCacheItems)
}

func (s *settingsState) developmentPage(pageCx *core.Scope) core.Node {
	levelItems := make([]core.Node, 0, len(logLevelChoices))
	for _, level := range logLevelChoices {
		levelItems = append(levelItems, s.app.adwContextMenuRadioItemFunc(
			nil,
			level.String,
			func() bool { return s.app.logLevel.Get() == level },
			func() { s.app.setLogLevel(level) },
		))
	}
	// desktopRow keeps a row that restarts the app or opens a folder, which
	// only desktops do.
	desktopRow := func(row core.Node) core.Node {
		if !desktop.IsAvailable(pageCx) {
			return nil
		}
		return row
	}
	children := []core.Node{
		s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsDevGroupTools(pageCx) }, nil,
			s.app.lockable(pageCx, "developer.properties",
				func() string { return locales.SettingsDevShowProperties(pageCx) },
				func() string { return s.app.settingText(pageCx, "developer.properties") },
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsDevShowProperties(pageCx) },
					func() string { return locales.SettingsDevShowPropertiesDesc(pageCx) },
					s.app.showProperties.Get,
					nil,
					s.app.setShowProperties,
				),
			),
			withTestID(s.app.adwActionRowFunc(
				pageCx,
				func() string { return locales.SettingsDevAccountData(pageCx) },
				func() string { return locales.SettingsDevAccountDataDesc(pageCx) },
				adwRowTrailingIcon(core.Icon{
					SVG: lucide.ChevronRight(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
					},
				}),
				func() { s.app.openAccountDataSource() },
			), "settings-dev-account-data"),
			withTestID(s.app.adwActionRowFunc(
				pageCx,
				func() string { return locales.SettingsDevAccessToken(pageCx) },
				func() string { return locales.SettingsDevAccessTokenDesc(pageCx) },
				adwRowTrailingIcon(core.Icon{
					SVG: lucide.Copy(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
					},
				}),
				func() { s.app.copyAccessToken(s.cx) },
			), "settings-dev-access-token"),
		),
		s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsAboutGroupDiagnostics(pageCx) }, nil,
			s.app.adwSettingComboRow(pageCx, "developer.log_level",
				func() string { return locales.SettingsDevLogLevel(pageCx) },
				func() string { return s.app.logLevel.Get().String() },
				nil,
				"settings-log-level",
				levelItems...,
			),
			desktopRow(s.app.adwActionRowFunc(
				pageCx,
				func() string {
					if s.app.diagnosticState.Get() == diagnosticOff {
						return locales.SettingsDevDiagnosticEnter(pageCx)
					}
					return locales.SettingsDevDiagnosticLeave(pageCx)
				},
				func() string {
					switch s.app.diagnosticState.Get() {
					case diagnosticOn:
						return locales.SettingsDevDiagnosticActive(pageCx, locales.TimeShort(pageCx, s.app.diagnosticSince.Local()))
					case diagnosticLeaving:
						return locales.SettingsDevDiagnosticExporting(pageCx)
					}
					return locales.SettingsDevDiagnosticDesc(pageCx)
				},
				core.Show{
					When: func() bool { return s.app.diagnosticState.Get() == diagnosticLeaving },
					Then: func(pageCx *core.Scope) core.Node {
						return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
					},
					Else: func(pageCx *core.Scope) core.Node {
						return adwRowTrailingIcon(core.Icon{
							SVG: lucide.RotateCw(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
							},
						})
					},
				},
				func() {
					if s.app.diagnosticState.Get() == diagnosticOff {
						s.app.restartInDiagnosticMode(s.cx)
						return
					}
					s.app.restartInNormalMode(s.cx)
				},
			)),
			s.app.adwActionRowFunc(
				pageCx,
				func() string { return locales.SettingsAboutCopyEnvironment(pageCx) },
				func() string { return locales.SettingsAboutCopyEnvironmentDesc(pageCx) },
				adwRowTrailingIcon(core.Icon{
					SVG: lucide.Copy(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
					},
				}),
				func() { s.app.copyEnvironmentInfo(s.cx) },
			),
			s.mediaFormatsRow(pageCx),
			s.app.adwActionRowFunc(
				pageCx,
				func() string { return locales.SettingsAboutExportDiagnostics(pageCx) },
				func() string { return locales.SettingsAboutExportDiagnosticsDesc(pageCx) },
				core.Show{
					When: s.app.diagnosticsExporting.Get,
					Then: func(pageCx *core.Scope) core.Node {
						return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
					},
					Else: func(pageCx *core.Scope) core.Node {
						return adwRowTrailingIcon(core.Icon{
							SVG: lucide.ChevronRight(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
							},
						})
					},
				},
				func() { s.app.exportDiagnostics(s.cx, nil) },
			),
			desktopRow(s.app.adwActionRowFunc(
				pageCx,
				func() string { return locales.SettingsAboutOpenLogs(pageCx) },
				func() string { return locales.SettingsAboutOpenLogsDesc(pageCx) },
				adwRowTrailingIcon(core.Icon{
					SVG: lucide.FolderOpen(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
					},
				}),
				func() { s.app.openLogsFolder(s.cx) },
			)),
		),
	}
	children = append(children,
		s.nativeComponentsGroup(pageCx),
		s.simulationGroup(pageCx),
		s.mediaMemoryGroup(pageCx),
	)
	return core.View{
		Style:    core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: children,
	}
}

// copyAccessToken puts the current account's Matrix access token on the
// clipboard.
func (a *App) copyAccessToken(cx *core.Scope) {
	var value string
	if a.accessTokenFn != nil {
		value = a.accessTokenFn()
	} else if svc := a.authService(); svc != nil {
		value = svc.AccessToken()
	}
	if value == "" {
		return
	}
	cx.SetClipboard(value)
	a.showToast(locales.SettingsDevCopiedAccessToken(cx))
}

var connectionSimChoices = []netfault.Connection{
	netfault.ConnectionOff,
	netfault.ConnectionSlow,
	netfault.ConnectionVerySlow,
	netfault.ConnectionLossy,
}

var serverSimChoices = []netfault.Server{
	netfault.ServerOff,
	netfault.ServerRateLimited,
	netfault.ServerFailing,
	netfault.ServerSilent,
	netfault.ServerGarbled,
}

func connectionSimLabel(cx *core.Scope, c netfault.Connection) string {
	switch c {
	case netfault.ConnectionSlow:
		return locales.SettingsDevSimConnectionSlow(cx)
	case netfault.ConnectionVerySlow:
		return locales.SettingsDevSimConnectionVerySlow(cx)
	case netfault.ConnectionLossy:
		return locales.SettingsDevSimConnectionLossy(cx)
	}
	return locales.SettingsDevSimOff(cx)
}

func serverSimLabel(cx *core.Scope, s netfault.Server) string {
	switch s {
	case netfault.ServerRateLimited:
		return locales.SettingsDevSimServerRateLimited(cx)
	case netfault.ServerFailing:
		return locales.SettingsDevSimServerFailing(cx)
	case netfault.ServerSilent:
		return locales.SettingsDevSimServerSilent(cx)
	case netfault.ServerGarbled:
		return locales.SettingsDevSimServerGarbled(cx)
	}
	return locales.SettingsDevSimOff(cx)
}

// simulationGroup picks the link and homeserver faults to simulate, and
// whether the mouse acts as touch where the platform can make it. The choices
// last until the app quits.
func (s *settingsState) simulationGroup(cx *core.Scope) core.Node {
	rows := func(choices int, label func(int) string, active func(int) bool, selectChoice func(int)) []core.Node {
		items := make([]core.Node, 0, choices)
		for i := range choices {
			items = append(items, s.app.adwContextMenuRadioItemFunc(
				nil,
				func() string { return label(i) },
				func() bool { return active(i) },
				func() { selectChoice(i) },
			))
		}
		return items
	}
	connItems := rows(len(connectionSimChoices),
		func(i int) string { return connectionSimLabel(cx, connectionSimChoices[i]) },
		func(i int) bool { return s.app.netFault.Get().Connection == connectionSimChoices[i] },
		func(i int) {
			s.app.setNetFault(netfault.Config{Connection: connectionSimChoices[i], Server: s.app.netFault.Get().Server})
		},
	)
	serverItems := rows(len(serverSimChoices),
		func(i int) string { return serverSimLabel(cx, serverSimChoices[i]) },
		func(i int) bool { return s.app.netFault.Get().Server == serverSimChoices[i] },
		func(i int) {
			s.app.setNetFault(netfault.Config{Connection: s.app.netFault.Get().Connection, Server: serverSimChoices[i]})
		},
	)
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevGroupSimulation(cx) }, nil,
		s.app.adwComboRowFunc(cx,
			func() string { return locales.SettingsDevSimConnection(cx) },
			func() string { return connectionSimLabel(cx, s.app.netFault.Get().Connection) },
			nil,
			"settings-sim-connection",
			connItems...,
		),
		s.app.adwComboRowFunc(cx,
			func() string { return locales.SettingsDevSimServer(cx) },
			func() string { return serverSimLabel(cx, s.app.netFault.Get().Server) },
			nil,
			"settings-sim-server",
			serverItems...,
		),
		core.Show{
			When: func() bool { return desktop.CanUseMouseAsTouch(cx) },
			Then: func(cx *core.Scope) core.Node {
				return withTestID(s.app.adwSwitchRowFunc(
					cx,
					func() string { return locales.SettingsDevMouseAsTouch(cx) },
					func() string { return locales.SettingsDevMouseAsTouchDesc(cx) },
					func() bool { return desktop.MouseAsTouch(cx) },
					nil,
					func(on bool) { desktop.SetMouseAsTouch(cx, on) },
				), "settings-mouse-as-touch")
			},
		},
	)
}

// setNetFault applies a simulated network fault at once. The choice is not
// saved and ends with the process.
func (a *App) setNetFault(c netfault.Config) {
	if a.netFault == nil || a.netFault.Get() == c {
		return
	}
	netfault.Set(c)
	a.netFault.Set(c)
	// Existing connections were dialed before the choice; reconnect them.
	if a.accounts != nil {
		go a.accounts.ApplyNetworkProxy()
	}
}

// simulationBanner shows a top-center pill for each simulation running, a
// network fault or the mouse acting as touch, so the run is not mistaken for
// a real failure or a touchscreen. Pressing one opens Developer settings,
// where the simulation is turned off.
func (a *App) simulationBanner(cx *core.Scope) core.Node {
	faulty := func() bool { return a.netFault != nil && !a.netFault.Get().Off() }
	touch := func() bool { return desktop.MouseAsTouch(cx) }
	return core.Show{
		When: func() bool { return faulty() || touch() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					top := uiPt(core.Points(12))
					if a.diagnosticState != nil && a.diagnosticState.Get() != diagnosticOff {
						top = uiPt(52)
					}
					return core.Style{
						Position:       core.Absolute,
						Top:            core.Pt(0),
						Left:           core.Pt(0),
						Right:          core.Pt(0),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						PointerEvents:  core.PointerEventsNone,
						Padding:        core.Edges{Top: top},
						PaddingEnv:     core.EnvEdges{Top: core.EnvSafeArea},
						Gap:            uiPt(6),
					}
				},
				Children: []core.Node{
					core.Show{When: faulty, Then: func(cx *core.Scope) core.Node {
						return a.simulationPill(lucide.Cable(), func() string { return locales.SettingsSimulationBanner(cx) })
					}},
					core.Show{When: touch, Then: func(cx *core.Scope) core.Node {
						return a.simulationPill(lucide.Pointer(), func() string { return locales.SettingsMouseAsTouchBanner(cx) })
					}},
				},
			}
		},
	}
}

// simulationPill is one of simulationBanner's pills: icon and text on the
// accent, opening Developer settings when pressed.
func (a *App) simulationPill(icon *core.SVG, text func() string) core.Node {
	return core.View{
		OnPress:       func(core.PressEvent) { a.openSettingsTab("development") },
		PointerEvents: core.PointerEventsOn,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Background:   p.Accent,
				Cursor:       core.CursorPointer,
				CornerRadius: uiPt(999),
				Padding:      edgesXY(uiPt(14), uiPt(6)),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(8),
				Hover:        &core.Style{Background: p.AccentHover},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: icon,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(13), Color: a.roles().OnAccent}
				},
			},
			core.Text{
				ContentFunc: text,
				StyleFunc: func() core.Style {
					return core.Style{
						Color:      a.roles().OnAccent,
						FontSize:   uiPt(13),
						FontWeight: core.FontWeightMedium,
					}
				},
			},
		},
	}
}

// memoryLimitStops are the stops of the Go runtime memory limit slider, in
// MB. The smallest stop is below the in-memory media cache threshold.
var memoryLimitStops = []int{128, 192, 256, 384, 512, 768, 1024, 1536, 2048}

// memoryLimitSettle is how long the memory limit slider rests before the new
// limit applies.
const memoryLimitSettle = 500 * time.Millisecond

// memoryLimitStop is the slider stop for mb, the highest stop not above it
// when mb is no stop.
func memoryLimitStop(mb int) int {
	i := 0
	for i+1 < len(memoryLimitStops) && memoryLimitStops[i+1] <= mb {
		i++
	}
	return i
}

// memoryLimitRow sets the Go runtime soft memory limit with a slider.
func (s *settingsState) memoryLimitRow(cx *core.Scope) core.Node {
	a := s.app
	title := func() string { return locales.SettingsDevMemoryLimit(cx) }
	return a.lockable(cx, "developer.memory.limit_mb", title, func() string { return s.formatCacheLimit(a.memoryLimitMB.Get()) }, s.settledSliderRow(cx, settledSliderRowConfig{
		testID:    "settings-memory-limit",
		title:     func() string { return locales.SettingsDevMemoryLimit(cx) },
		source:    a.memoryLimitMB,
		stops:     memoryLimitStops,
		stopIndex: memoryLimitStop,
		settle:    memoryLimitSettle,
		disabled:  func() bool { return !a.memoryLimitEnabled.Get() },
		onCommit:  a.setMemoryLimitMB,
	}))
}

// mediaMemoryGroup sets the in-memory media cache and the Go runtime memory
// limit: how much the cache may hold, how many items per kind, and the soft
// memory budget.
func (s *settingsState) mediaMemoryGroup(cx *core.Scope) core.Node {
	limit := func(key string, label, value func() string, presets []int, current func() int, set func(int), format func(int) string, disabled func() bool) core.Node {
		opts := make([]adwToggleOption, 0, len(presets))
		for _, preset := range presets {
			n := preset
			opts = append(opts, adwToggleOption{
				Label:    format(n),
				Active:   func() bool { return current() == n },
				Disabled: disabled,
				OnPress: func() {
					if disabled != nil && disabled() {
						return
					}
					set(n)
				},
			})
		}
		dim := func() core.Opacity {
			if disabled != nil && disabled() {
				return core.Alpha(0.45)
			}
			return core.Alpha(1)
		}
		return s.app.lockable(cx, key, label, value, core.View{
			Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							ContentFunc: label,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: s.app.roles().Text, Opacity: dim()}
							},
						},
						core.Text{
							ContentFunc: value,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(12), Color: s.app.roles().TextMuted, Opacity: dim()}
							},
						},
					},
				},
				s.app.adwToggleGroupNode(cx, label, false, opts),
			},
		})
	}
	sizeLocked := func() bool {
		if s.app.memoryLimitEnabled == nil || s.app.memoryLimitMB == nil {
			return false
		}
		return memoryLimitForcesMediaCache(s.app.memoryLimitEnabled.Get(), s.app.memoryLimitMB.Get())
	}
	mon := newMemoryMonitor(cx, s.app)
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevGroupMediaMemory(cx) }, nil,
		s.memoryOverviewRow(cx, mon),
		s.memoryDetailsRow(cx, mon),
		s.app.lockableSwitch(cx, "developer.memory.idle_reclaim", s.app.adwSwitchRowFunc(
			cx,
			func() string { return locales.SettingsDevIdleReclaim(cx) },
			func() string { return locales.SettingsDevIdleReclaimDesc(cx) },
			s.app.idleReclaimEnabled.Get,
			nil,
			s.app.setIdleReclaim,
		), func() string { return locales.SettingsDevIdleReclaim(cx) }),
		s.app.lockableSwitch(cx, "developer.memory.limit", s.app.adwSwitchRowFunc(
			cx,
			func() string { return locales.SettingsDevEnableMemoryLimit(cx) },
			func() string { return locales.SettingsDevMemoryLimitDesc(cx) },
			s.app.memoryLimitEnabled.Get,
			nil,
			s.app.setMemoryLimitEnabled,
		), func() string { return locales.SettingsDevEnableMemoryLimit(cx) }),
		s.memoryLimitRow(cx),
		limit("developer.memory.cache_mb",
			func() string { return locales.SettingsDevMediaMemorySize(cx) },
			func() string { return s.formatCacheLimit(s.app.memoryCacheMB.Get()) },
			mediaCacheSizeOptions,
			s.app.memoryCacheMB.Get,
			func(mb int) { s.app.setMediaMemory(mb, s.app.memoryCacheItems.Get()) },
			s.formatCacheLimit,
			sizeLocked,
		),
		limit("developer.memory.cache_items",
			func() string { return locales.SettingsDevMediaMemoryItems(cx) },
			func() string { return strconv.Itoa(s.app.memoryCacheItems.Get()) },
			[]int{1024, 2048, 4096, 8192},
			s.app.memoryCacheItems.Get,
			func(items int) { s.app.savePrefs(func(p *config.Preferences) { p.MemoryCacheItems = items }) },
			strconv.Itoa,
			nil,
		),
	)
}
