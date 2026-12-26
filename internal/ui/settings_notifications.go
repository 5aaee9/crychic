// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func (s *settingsState) notificationsPage(cx *core.Scope) core.Node {
	s.app.refreshNotificationPermission(cx)
	permission := s.app.notifyPermission
	prefs := s.app.notifyPrefs.Get
	blocked := s.app.notificationsBlocked
	enabled := func() bool { return prefs().Enabled && !blocked() }
	disabled := func() bool { return !enabled() }
	update := func(edit func(*config.NotificationPrefs)) {
		next := prefs()
		edit(&next)
		s.app.setNotificationPrefs(next)
	}
	notificationSwitch := func(title func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
		return s.app.adwSwitch(cx, title, checked, isDisabled, onChange)
	}
	switchRow := func(key string, title func() string, subtitle func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
		return s.app.lockableSwitch(cx, key, s.app.adwSwitchRowFunc(cx, title, subtitle, checked, isDisabled, onChange), title)
	}
	openSystemSettings := func() {
		cx.OpenPermissionSettings(core.PermissionNotifications, func(opened bool) {
			if !opened {
				cx.Post(func() { s.app.showToast(locales.SettingsNotifOpenSettingsFailed(cx)) })
			}
		})
	}
	showNotifTitle := func() string { return locales.SettingsNotifShow(cx) }
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsNotifGroupThisDevice(cx) }, nil,
				s.app.lockableSwitch(cx, "notifications.enabled", s.app.adwActionRowFunc(cx, showNotifTitle,
					func() string {
						switch permission.Get() {
						case core.NotificationsDenied:
							return locales.SettingsNotifBlocked(cx)
						case core.NotificationsUnavailable:
							return locales.SettingsNotifUnavailable(cx)
						default:
							return ""
						}
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(12), FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return permission.Get() == core.NotificationsDenied },
								Then: func(cx *core.Scope) core.Node {
									return s.app.adwCompactButton(cx, func() string { return locales.SettingsNotifOpenSettings(cx) }, adwButtonRegular, openSystemSettings)
								},
							},
							notificationSwitch(showNotifTitle, enabled, blocked, func(on bool) {
								s.app.switchNotifications(cx, on)
							}),
						},
					},
					nil,
				), showNotifTitle),
				switchRow("notifications.show_content", func() string { return locales.SettingsNotifShowContent(cx) }, nil,
					func() bool { return prefs().ShowContent },
					disabled,
					func(on bool) { update(func(p *config.NotificationPrefs) { p.ShowContent = on }) },
				),
				switchRow("notifications.sound", func() string { return locales.SettingsNotifPlaySound(cx) }, nil,
					func() bool { return prefs().Sound },
					disabled,
					func(on bool) { update(func(p *config.NotificationPrefs) { p.Sound = on }) },
				),
			),
			s.app.pushGroup(cx, disabled),
			core.Group(s.app.accountNotifyGroups(cx)),
			s.app.emailNotifyGroup(cx),
		},
	}
}
