// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic/internal/locales"
)

// updateChannels are the updater channels in order of stability; "" is the
// default stream, which carries releases.
var updateChannels = []string{"", "beta", "canary"}

func updateChannelLabel(cx *core.Scope, channel string) string {
	switch channel {
	case "beta":
		return locales.SettingsUpdateChannelBeta(cx)
	case "canary":
		return locales.SettingsUpdateChannelCanary(cx)
	}
	return locales.SettingsUpdateChannelStable(cx)
}

// updatesGroup is shown only for copies that update themselves from a feed.
func (s *settingsState) updatesGroup(cx *core.Scope) core.Node {
	items := make([]core.Node, 0, len(updateChannels))
	for _, channel := range updateChannels {
		items = append(items, s.app.adwContextMenuRadioItemFunc(
			nil,
			func() string { return updateChannelLabel(cx, channel) },
			func() bool { return updater.Status(cx).Channel == channel },
			func() { updater.SetChannel(cx, channel) },
		))
	}
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsUpdates(cx) }, nil,
		s.app.adwComboRowFunc(cx,
			func() string { return locales.SettingsUpdateChannel(cx) },
			func() string { return updateChannelLabel(cx, updater.Status(cx).Channel) },
			nil,
			"settings-update-channel",
			items...,
		),
		s.app.adwSwitchRowFunc(cx,
			func() string { return locales.SettingsUpdateAutomatic(cx) },
			nil,
			func() bool { return updater.Status(cx).AutomaticChecks },
			nil,
			func(on bool) { updater.SetAutomaticChecks(cx, on) },
		),
		withTestID(s.app.adwActionRowFunc(cx,
			func() string { return locales.SettingsUpdateCheck(cx) },
			func() string {
				st := updater.Status(cx)
				switch {
				case st.Available.Version != "":
					return locales.SettingsUpdateAvailable(cx, st.Available.Version)
				case !st.LastCheck.IsZero():
					return locales.SettingsUpdateLastChecked(cx, locales.DateMonthDayTime(cx, st.LastCheck.Local()))
				}
				return ""
			},
			adwRowTrailingIcon(core.Icon{
				SVG: lucide.RotateCw(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: s.app.roles().TextSecondary}
				},
			}),
			func() { updater.Check(cx) },
		), "settings-update-check"),
	)
}
