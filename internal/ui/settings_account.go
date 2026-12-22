// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

// accountLoading reports whether anything on the Account tab is loading.
func (s *settingsState) accountLoading() bool {
	return s.app.account.loading.Get() || s.app.threePID.loading.Get()
}

// refreshAccountTab reloads what the Account tab shows.
func (s *settingsState) refreshAccountTab() {
	s.app.refreshAccount(s.cx)
	if s.app.threePIDsLoaded() {
		s.app.refreshThreePIDs(s.cx)
		s.app.resetThreePIDDiscovery()
	}
}

// accountPage lists what can be done with the account itself. Each group
// decides on its own whether it applies, from where the account is managed
// and what the server allows.
func (s *settingsState) accountPage(cx *core.Scope) core.Node {
	a := s.app
	acc := a.account
	return core.Show{
		When: a.isGuestAccount,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
				Children: []core.Node{
					a.adwPreferencesGroupFunc(cx, nil, nil,
						withTestID(
							a.adwActionRowFunc(
								cx,
								func() string { return locales.GuestUpgradeTitle(cx) },
								func() string { return locales.GuestAccountRowSubtitle(cx) },
								a.adwCompactButton(cx, func() string { return locales.GuestUpgradeAction(cx) }, adwButtonSuggested, func() {
									a.guestUpgradeOpen.Set(true)
								}),
								func() { a.guestUpgradeOpen.Set(true) },
							),
							"settings-guest-upgrade-row",
						),
						withTestID(
							a.adwActionRowFunc(
								cx,
								func() string { return locales.SettingsTabServer(cx) },
								func() string { return s.accountSnapshot().UserID.Homeserver() },
								adwRowTrailingIcon(core.Icon{
									SVG:       lucide.ChevronRight(),
									StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
								}),
								func() { s.pushSubpage("server") },
							),
							"settings-server-row",
						),
					),
					a.identityServerGroup(cx),
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return acc.loading.Get() && a.accountVia() == nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
								Children: []core.Node{
									nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return acc.err.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: acc.err.Get,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().Danger}
								},
							}
						},
					},
					a.adwPreferencesGroupFunc(cx, nil, nil,
						withTestID(
							a.adwActionRowFunc(
								cx,
								func() string { return locales.SettingsTabDevices(cx) },
								func() string {
									if list := a.ownDevices.list.Get(); list != nil {
										return locales.SettingsDevicesInactiveCount(cx, len(*list))
									}
									return ""
								},
								adwRowTrailingIcon(core.Icon{
									SVG:       lucide.ChevronRight(),
									StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
								}),
								func() { s.pushSubpage("devices") },
							),
							"settings-devices-row",
						),
						withTestID(
							a.adwActionRowFunc(
								cx,
								func() string { return locales.SettingsTabServer(cx) },
								func() string { return s.accountSnapshot().UserID.Homeserver() },
								adwRowTrailingIcon(core.Icon{
									SVG:       lucide.ChevronRight(),
									StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
								}),
								func() { s.pushSubpage("server") },
							),
							"settings-server-row",
						),
					),
					// Above the groups that load later, which would push it away once revealed.
					a.identityServerGroup(cx),
					a.accountPageGroup(cx),
					a.passwordGroup(cx),
					a.threePIDGroups(cx),
					a.logoutAllGroup(cx),
					a.deactivateGroup(cx),
				},
			}
		},
	}
}
