// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/locales"
	"crychic/internal/theme"
)

const (
	startupPending       = "pending"
	startupDowngrade     = "downgrade"
	startupProgressDelay = 200 * time.Millisecond
)

// DowngradeInfo describes why startup is blocked because local data belongs
// to a newer Crychic build.
type DowngradeInfo struct {
	CurrentVersion  string
	RequiredVersion string
}

// DowngradeInfoFromError classifies err when it indicates an app or database
// downgrade refusal.
func DowngradeInfoFromError(err error, currentVersion string) (DowngradeInfo, bool) {
	if err == nil {
		return DowngradeInfo{}, false
	}
	var appErr *dbguard.AppDowngradeError
	if errors.As(err, &appErr) {
		return DowngradeInfo{
			CurrentVersion:  cmp.Or(strings.TrimSpace(currentVersion), strings.TrimSpace(appErr.CurrentVersion), strings.TrimSpace(appErr.CurrentBuild)),
			RequiredVersion: cmp.Or(strings.TrimSpace(appErr.RecordedVersion), strings.TrimSpace(appErr.RecordedBuild)),
		}, true
	}
	if errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		return DowngradeInfo{
			CurrentVersion: strings.TrimSpace(currentVersion),
		}, true
	}
	return DowngradeInfo{}, false
}

// SetStartupPending holds the app on its window background until startup completes or progress is shown. Call it before Root.
func (a *App) SetStartupPending() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = startupPending
}

// SetStartupDowngrade transitions the app into an irreversible blocking view
// stating that local data requires a newer build. It may run before Root.
func (a *App) SetStartupDowngrade(info DowngradeInfo) {
	a.startupDowngrade = info
	a.startupRetry = nil
	a.startupMode = startupDowngrade
	if a.startupState != nil {
		a.startupState.Set(startupDowngrade)
	}
}

// IsStartupDowngraded reports whether startup was blocked due to a downgrade.
func (a *App) IsStartupDowngraded() bool {
	if a.startupState != nil {
		return a.startupState.GetUntracked() == startupDowngrade
	}
	return a.startupMode == startupDowngrade
}

// DowngradeBlockedView returns a standalone, side-effect-free root view for
// blocking startup before settings or accounts are opened.
func DowngradeBlockedView(info DowngradeInfo, onQuit func()) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		light := theme.Builtin.Lookup("", false)
		dark := theme.Builtin.Lookup("", true)
		look := func() theme.Look {
			var l theme.Look
			if cx.Env().IncreaseContrast() {
				l.Contrast = config.ContrastHard
				l.HighContrast = true
			}
			return l
		}
		rolesMemo := core.NewMemo(cx, func() theme.Roles {
			v := light
			if cx.Env().Dark() {
				v = dark
			}
			return theme.Derive(v, look())
		})
		cx.Effect(func() {
			cx.SetTheme(BuildThemeFor(light, dark, look()))
		})
		desktop.SetTitle(cx, appTitle)
		return core.View{
			StyleFunc: func() core.Style {
				p := rolesMemo.Get()
				return core.Style{
					FlexGrow:   1,
					Width:      core.Pct(100),
					Height:     core.Pct(100),
					Background: p.View,
					Color:      p.Text,
					FontSize:   14,
				}
			},
			Children: []core.Node{
				renderDowngradeView(cx, rolesMemo.Get, info, onQuit),
			},
		}
	}
}

func formatDowngradeDescription(cx *core.Scope, info DowngradeInfo) string {
	cur := strings.TrimSpace(info.CurrentVersion)
	req := strings.TrimSpace(info.RequiredVersion)
	if req != "" && cur != "" {
		return locales.StartupDowngradeVersionDesc(cx, req, cur)
	}
	if cur != "" {
		return locales.StartupDowngradeDataDesc(cx, cur)
	}
	return locales.StartupDowngradeGenericDesc(cx)
}

func renderDowngradeView(cx *core.Scope, roles func() theme.Roles, info DowngradeInfo, onQuit func()) core.Node {
	quit := onQuit
	if quit == nil {
		quit = cx.Quit
	}
	return core.View{
		TestID: "startup-downgrade-view",
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(32),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Width: core.Pct(100), MaxWidth: core.Pt(440)},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.ShieldAlert(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 48, Color: roles().TextFaint}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.StartupDowngradeTitle(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   20,
								FontWeight: core.FontWeightBold,
								Color:      roles().Text,
								TextAlign:  core.TextAlignCenter,
							}
						},
					},
					core.Text{
						ContentFunc: func() string { return formatDowngradeDescription(cx, info) },
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:  13.5,
								Color:     roles().TextMuted,
								TextAlign: core.TextAlignCenter,
							}
						},
					},
					nsui.Button{
						TextFunc: func() string { return locales.CommonQuit(cx) },
						OnPress:  quit,
						Style:    core.Style{Height: core.Pt(34), CornerRadius: 8, Margin: core.Edges{Top: 6}},
					},
				},
			},
		},
	}
}

func (a *App) startupView(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(32),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Width: core.Pct(100), MaxWidth: core.Pt(420)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Height: core.Pt(32), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.startupState.Get() == "loading" },
								Then: func(*core.Scope) core.Node {
									return nsui.Spinner{Size: 28, LineWidth: 2.5, Tint: func() core.Color { return a.roles().Accent }}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string {
							if a.startupState.Get() == "loading" {
								return locales.StartupUnlocking(cx)
							}
							return locales.StartupUnlockFailed(cx)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 18, FontWeight: core.FontWeightBold, Color: a.roles().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(80), AlignItems: core.AlignCenter, Gap: 14},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.startupState.Get() == "error" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										core.Text{
											ContentFunc: func() string { return locales.StartupUnlockFailedDesc(cx) },
											StyleFunc:   func() core.Style { return core.Style{FontSize: 13.5, Color: a.roles().TextMuted} },
										},
										nsui.Button{
											TextFunc: func() string { return locales.CommonRetry(cx) },
											OnPress:  a.startupRetry,
											Style:    core.Style{Height: core.Pt(34), CornerRadius: 8},
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}
}
