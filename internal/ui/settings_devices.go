// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"

	"crychic/internal/theme"
)

func (s *settingsState) devicesPage(cx *core.Scope) core.Node {
	a := s.app
	d := a.ownDevices
	// A finished verification changes some device's trust, so reload the list.
	verification := a.verificationMemo(cx)
	wasActive := core.Untracked(cx, func() bool { return verification.Get().Active() })
	cx.Effect(func() {
		active := verification.Get().Active()
		if wasActive && !active && d.list.GetUntracked() != nil {
			cx.Untrack(func() { a.refreshOwnDevices(cx) })
		}
		wasActive = active
	})
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(14)},
		Children: []core.Node{
			a.loginTokenGroup(cx),
			core.Dynamic(func(cx *core.Scope) core.Node {
				listPtr := d.list.Get()
				if d.loading.Get() && listPtr == nil {
					return core.View{
						Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }},
						},
					}
				}
				if errStr := d.err.Get(); errStr != "" {
					return core.Text{
						Content: errStr,
						Style:   core.Style{FontSize: uiPt(13), Color: theme.ColorDanger},
					}
				}
				var list []matrix.OwnDeviceInfo
				if listPtr != nil {
					list = *listPtr
				}
				if len(list) == 0 {
					return core.Text{
						ContentFunc: func() string { return locales.SettingsDevicesEmpty(cx) },
						Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
					}
				}
				groups := groupOwnDevices(list, a.now())
				var children []core.Node
				if groups.current != nil {
					children = append(children, a.adwPreferencesGroupFunc(cx,
						func() string { return locales.SettingsDevicesThisDevice(cx) }, nil,
						a.ownDeviceRow(cx, *groups.current)))
				}
				if len(groups.active) > 0 {
					rows := make([]core.Node, 0, len(groups.active))
					for _, dev := range groups.active {
						rows = append(rows, a.ownDeviceRow(cx, dev))
					}
					children = append(children, a.adwPreferencesGroupFunc(cx,
						func() string { return locales.SettingsDevicesOtherGroup(cx) }, nil, rows...))
				}
				if len(groups.inactive) > 0 {
					children = append(children, a.inactiveDevicesGroup(cx, groups.inactive))
				}
				if len(groups.active)+len(groups.inactive) > 0 {
					children = append(children, core.Show{
						When: func() bool { return d.signOutVia.Get().available() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{AlignItems: core.AlignStart},
								Children: []core.Node{
									a.adwCompactButton(cx, func() string { return locales.DeviceSignOutOthers(cx) }, adwButtonDestructive, func() {
										a.beginDeviceSignOut(cx, nil)
									}),
								},
							}
						},
					})
				}
				return core.View{Style: core.Style{Gap: uiPt(14)}, Children: children}
			}),
		},
	}
}

func (a *App) inactiveDevicesGroup(cx *core.Scope, inactive []matrix.OwnDeviceInfo) core.Node {
	expanded := a.ownDevices.inactiveExpanded
	count := len(inactive)
	toggle := a.adwActionRowFunc(cx,
		func() string { return locales.SettingsDevicesInactiveCount(cx, count) },
		nil,
		adwRowTrailingIcon(core.Icon{
			SVGFunc: func() *core.SVG {
				if expanded.Get() {
					return lucide.ChevronUp()
				}
				return lucide.ChevronDown()
			},
			Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
		}),
		func() { expanded.Set(!expanded.GetUntracked()) },
	)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		rows := []core.Node{toggle}
		if expanded.Get() {
			for _, dev := range inactive {
				rows = append(rows, a.ownDeviceRow(cx, dev))
			}
		}
		return a.adwPreferencesGroupFunc(cx,
			func() string { return locales.SettingsDevicesInactiveGroup(cx) },
			func() string { return locales.SettingsDevicesInactiveDesc(cx, int(deviceInactiveAfter.Hours()/24)) },
			rows...)
	})
}

func (a *App) ownDeviceRow(cx *core.Scope, d matrix.OwnDeviceInfo) core.Node {
	subFn := func() string {
		metaParts := []string{string(d.DeviceID)}
		if !d.LastSeen.IsZero() {
			metaParts = append(metaParts, locales.DateMonthDayTime(cx, d.LastSeen.Local()))
		}
		if d.LastSeenIP != "" {
			metaParts = append(metaParts, d.LastSeenIP)
		}
		return strings.Join(metaParts, " · ")
	}
	return core.View{
		LabelFunc: func() string { return d.DisplayName },
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(10),
			Padding:    edgesXY(uiPt(14), uiPt(10)),
			Hover:      &core.Style{Background: theme.ColorHover},
		},
		OnPress: func(core.PressEvent) { a.openDeviceDetailsDialog(d.DeviceID) },
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						Content:  d.DisplayName,
						MaxLines: 1,
						Style: core.Style{
							FontSize:   uiPt(13.5),
							FontWeight: core.FontWeightSemibold,
							Color:      theme.ColorText,
						},
					},
					core.Text{
						ContentFunc: subFn,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(11.5), Color: a.roles().TextMuted}
						},
					},
				},
			},
			a.deviceShieldIcon(d),
			adwRowTrailingIcon(core.Icon{
				SVG:   lucide.ChevronRight(),
				Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
			}),
		},
	}
}
