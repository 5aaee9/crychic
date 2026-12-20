// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func (s *settingsState) privacyPage(pageCx *core.Scope) core.Node {
	directCallOptions := []adwToggleOption{
		{
			LabelFunc: func() string { return locales.SettingsPrivacyDirectCallsOff(pageCx) },
			Active:    func() bool { return s.app.directCalls.Get().Policy == config.DirectCallOff },
			OnPress:   func() { s.app.setDirectCallPolicy(config.DirectCallOff) },
		},
		{
			LabelFunc: func() string { return locales.SettingsPrivacyDirectCallsDM(pageCx) },
			Active:    func() bool { return s.app.directCalls.Get().Policy == config.DirectCallDirectChats },
			OnPress:   func() { s.app.setDirectCallPolicy(config.DirectCallDirectChats) },
		},
		{
			LabelFunc: func() string { return locales.SettingsPrivacyDirectCallsAll(pageCx) },
			Active:    func() bool { return s.app.directCalls.Get().Policy == config.DirectCallAllRooms },
			OnPress:   func() { s.app.setDirectCallPolicy(config.DirectCallAllRooms) },
		},
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !s.app.isGuestAccount() },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						s.roomKeysGroup(cx),
						s.recoveryGroup(cx),
						s.securityStatusGroup(cx),
						s.localProtectionGroup(cx),
					}
				},
			},
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupActivity(pageCx) }, nil,
				s.app.lockableSwitch(pageCx, "privacy.private_read_receipts", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyPrivateReadReceipts(pageCx) },
					func() string { return locales.SettingsPrivacyPrivateReadReceiptsDesc(pageCx) },
					s.app.privateReadReceipts.Get,
					nil,
					s.app.setPrivateReadReceipts,
				), func() string { return locales.SettingsPrivacyPrivateReadReceipts(pageCx) }),
				s.app.lockableSwitch(pageCx, "privacy.typing_notifications", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyTypingNotifications(pageCx) },
					func() string { return locales.SettingsPrivacyTypingNotificationsDesc(pageCx) },
					func() bool { return !s.app.disableTypingNotifications.Get() },
					nil,
					s.app.setSendTypingNotifications,
				), func() string { return locales.SettingsPrivacyTypingNotifications(pageCx) }),
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupMedia(pageCx) }, nil,
				s.app.mediaPreviewSettingRows(pageCx, s.accountSnapshot)...,
			),
			core.Show{
				When: func() bool { return !s.app.isGuestAccount() },
				Then: func(cx *core.Scope) core.Node {
					return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsPrivacyGroupEncryption(cx) }, nil,
						s.app.lockableSwitch(cx, "security.never_send_to_unverified", s.app.adwSwitchRowFunc(
							cx,
							func() string { return locales.SettingsPrivacyNeverSendUnverified(cx) },
							func() string { return locales.SettingsPrivacyNeverSendUnverifiedDesc(cx) },
							s.app.neverSendUnverified.Get,
							nil,
							s.app.setNeverSendToUnverified,
						), func() string { return locales.SettingsPrivacyNeverSendUnverified(cx) }),
					)
				},
			},
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupLinks(pageCx) }, nil,
				s.app.lockableSwitch(pageCx, "privacy.url_previews", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyURLPreviews(pageCx) },
					func() string {
						if !s.app.previewURLEnabled.Get() {
							return locales.SettingsPrivacyURLPreviewsUnavailable(pageCx)
						}
						return locales.SettingsPrivacyURLPreviewsDesc(pageCx)
					},
					func() bool { return s.app.previewURLEnabled.Get() && !s.app.disableURLPreviews.Get() },
					func() bool { return !s.app.previewURLEnabled.Get() },
					s.app.setURLPreviews,
				), func() string { return locales.SettingsPrivacyURLPreviews(pageCx) }),
				s.app.lockableSwitch(pageCx, "privacy.url_previews_in_encrypted", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyURLPreviewsEncrypted(pageCx) },
					func() string { return locales.SettingsPrivacyURLPreviewsEncryptedDesc(pageCx) },
					func() bool {
						return s.app.previewURLEnabled.Get() && !s.app.disableURLPreviews.Get() && s.app.urlPreviewsInEncrypted.Get()
					},
					func() bool { return !s.app.previewURLEnabled.Get() || s.app.disableURLPreviews.Get() },
					s.app.setURLPreviewsInEncrypted,
				), func() string { return locales.SettingsPrivacyURLPreviewsEncrypted(pageCx) }),
			),
			s.app.adwPreferencesGroupFunc(
				pageCx,
				func() string { return locales.SettingsPrivacyGroupDirectCalls(pageCx) },
				func() string { return locales.SettingsPrivacyDirectCallsDesc(pageCx) },
				s.app.lockable(pageCx, "direct_calls.policy", func() string { return locales.SettingsPrivacyDirectCalls(pageCx) }, activeToggleLabel(directCallOptions),
					s.app.adwTitledToggleRow(pageCx, func() string { return locales.SettingsPrivacyDirectCalls(pageCx) }, directCallOptions),
				),
				s.app.lockableSwitch(pageCx, "direct_calls.prefer_direct", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyDirectCallsPrefer(pageCx) },
					func() string { return locales.SettingsPrivacyDirectCallsPreferDesc(pageCx) },
					func() bool {
						p := s.app.directCalls.Get()
						return p.Policy != config.DirectCallOff && p.PreferDirect
					},
					func() bool { return s.app.directCalls.Get().Policy == config.DirectCallOff },
					s.app.setDirectCallPreferDirect,
				), func() string { return locales.SettingsPrivacyDirectCallsPrefer(pageCx) }),
				s.app.lockableSwitch(pageCx, "direct_calls.allow_alongside", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyDirectCallsAlongside(pageCx) },
					func() string { return locales.SettingsPrivacyDirectCallsAlongsideDesc(pageCx) },
					func() bool {
						p := s.app.directCalls.Get()
						return p.Policy != config.DirectCallOff && p.AllowAlongside
					},
					func() bool { return s.app.directCalls.Get().Policy == config.DirectCallOff },
					s.app.setDirectCallAlongside,
				), func() string { return locales.SettingsPrivacyDirectCallsAlongside(pageCx) }),
				s.app.lockableSwitch(pageCx, "direct_calls.relay_only", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyDirectCallsRelay(pageCx) },
					func() string { return locales.SettingsPrivacyDirectCallsRelayDesc(pageCx) },
					func() bool {
						p := s.app.directCalls.Get()
						return p.Policy != config.DirectCallOff && p.RelayOnly
					},
					func() bool { return s.app.directCalls.Get().Policy == config.DirectCallOff },
					s.app.setDirectCallRelayOnly,
				), func() string { return locales.SettingsPrivacyDirectCallsRelay(pageCx) }),
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupInvites(pageCx) }, nil,
				s.app.adwActionRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
					func() string { return locales.SettingsPrivacyBlockInvitesDesc(pageCx) },
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(8),
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(uiPt(16)),
									Height:         core.Pt(uiPt(16)),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.Show{
										When: s.savingBlockInvites.Get,
										Then: func(pageCx *core.Scope) core.Node {
											return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }}
										},
									},
								},
							},
							s.app.adwSwitch(
								pageCx,
								func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
								s.blockInvitesValue,
								s.savingBlockInvites.Get,
								s.setBlockInvites,
							),
						},
					},
					nil,
				),
			),
			s.app.identityServerGroup(pageCx),
			s.app.ignoredUsersGroup(pageCx),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupReports(pageCx) }, nil,
				s.app.lockableSwitch(pageCx, "privacy.redact_reports", s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyRedactReports(pageCx) },
					func() string { return locales.SettingsPrivacyRedactReportsDesc(pageCx) },
					s.app.redactReports,
					nil,
					s.app.setRedactReports,
				), func() string { return locales.SettingsPrivacyRedactReports(pageCx) }),
			),
		},
	}
}
