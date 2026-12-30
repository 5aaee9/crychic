// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/screencapture"

	"crychic/internal/locales"
)

// settingsFlashTime is how long a setting found by a search stays marked.
const settingsFlashTime = 1500 * time.Millisecond

// settingsAnchors lets a search reveal a row or group of the settings by its
// title.
type settingsAnchors struct {
	// reveal is the title to reveal, "" when none is asked for.
	reveal *core.Signal[string]
	// flash is the title of the row marked as found.
	flash *core.Signal[string]
}

var settingsAnchorsKey = core.NewKey[*settingsAnchors]("crychic.settings-anchors", nil)

// settingsAnchor makes node, a settings row or group titled title, one a
// search reveals; marked when mark is set. Outside the settings it is node.
func (a *App) settingsAnchor(cx *core.Scope, title func() string, node core.Node, mark bool) core.Node {
	anchors := settingsAnchorsKey.Use(cx)
	if anchors == nil || title == nil {
		return node
	}
	v, ok := node.(core.View)
	if !ok {
		v = core.View{Children: []core.Node{node}}
	}
	if v.Ref == nil {
		v.Ref = new(core.Ref)
	}
	ref := v.Ref
	var flashTimer *scopeTimer
	cx.Effect(func() {
		t := anchors.reveal.Get()
		if t == "" || title() != t {
			return
		}
		cx.Untrack(func() {
			anchors.reveal.Set("")
			// The page that holds the row lays out in the same turn.
			cx.Post(func() { ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignCenter, Animated: true}) })
			if mark {
				anchors.flash.Set(t)
				if flashTimer == nil {
					flashTimer = newScopeTimer(cx)
				}
				flashTimer.After(settingsFlashTime, func() {
					if anchors.flash.GetUntracked() == t {
						anchors.flash.Set("")
					}
				})
			}
		})
	})
	if !mark {
		return v
	}
	rowStyle := v.StyleFunc
	v.StyleFunc = func() core.Style {
		var s core.Style
		if rowStyle != nil {
			s = rowStyle()
		}
		s.Transition = core.Transition{Duration: motionPane, Easing: snappyCurve, Properties: core.TransitionBackground}
		if f := anchors.flash.Get(); f != "" && f == title() {
			s.Background = a.roles().Active
		}
		return s
	}
	return v
}

// settingsEntry is a setting the search palette finds: label on the
// settings tab, revealing the row or group titled anchor there, or the tab's
// top when anchor is nil.
type settingsEntry struct {
	tab    string
	label  func(locales.Messages) string
	anchor func(locales.Messages) string
	// developer entries are listed only in developer mode.
	developer bool
	// shown reports whether the tab shows the row or group the entry reveals,
	// nil for always.
	shown func(*core.Scope) bool
}

// settingsEntries are the settings the search palette finds. Each anchor
// titles a row or group its tab shows, which TestSettingsEntriesReveal
// checks.
var settingsEntries = []settingsEntry{
	{tab: "profile", label: locales.Messages.SettingsTabProfile},
	{tab: "profile", label: locales.Messages.SettingsStatusMessage, anchor: locales.Messages.SettingsStatusMessage},
	{tab: "profile", label: locales.Messages.SettingsMatrixID},
	{tab: "profile", label: locales.Messages.SettingsGroupPresence, anchor: locales.Messages.SettingsGroupPresence},
	{tab: "profile", label: locales.Messages.SettingsPresenceMode, anchor: locales.Messages.SettingsPresenceMode},
	{tab: "profile", label: locales.Messages.SettingsBio, anchor: locales.Messages.SettingsGroupPresence},
	{tab: "profile", label: locales.Messages.SettingsPronouns, anchor: locales.Messages.SettingsGroupPresence},
	{tab: "profile", label: locales.Messages.SettingsTimeZone, anchor: locales.Messages.SettingsGroupPresence},
	{tab: "profile", label: locales.Messages.SettingsAutoAway, anchor: locales.Messages.SettingsGroupPresence},

	{tab: "general", label: locales.Messages.SettingsTabGeneral},
	{tab: "general", label: locales.Messages.Language, anchor: locales.Messages.Language},
	{tab: "general", label: locales.Messages.SettingsSendKey, anchor: locales.Messages.SettingsSendKey},
	{tab: "general", label: locales.Messages.SettingsPublicRoomSearch, anchor: locales.Messages.SettingsPublicRoomSearch},
	{tab: "general", label: locales.Messages.SettingsNameDisambiguation, anchor: locales.Messages.SettingsNameDisambiguation},
	{tab: "general", label: locales.Messages.SettingsAutoSpacing, anchor: locales.Messages.SettingsAutoSpacing},
	{tab: "general", label: locales.Messages.SettingsShowJoinLeaves, anchor: locales.Messages.SettingsShowJoinLeaves},
	{tab: "general", label: locales.Messages.SettingsShowDeletedMessages, anchor: locales.Messages.SettingsShowDeletedMessages},
	{tab: "general", label: locales.Messages.SettingsSearchServers, anchor: locales.Messages.SettingsSearchServers},
	{tab: "interface", label: locales.Messages.SettingsTabInterface},
	{tab: "interface", label: locales.Messages.AppearanceMode, anchor: locales.Messages.AppearanceMode},
	{tab: "interface", label: locales.Messages.SettingsInterfaceScale, anchor: locales.Messages.SettingsInterfaceScale},
	{tab: "interface", label: locales.Messages.AppearanceColorScheme, anchor: locales.Messages.AppearanceColorScheme},
	{tab: "interface", label: locales.Messages.AppearanceContrast, anchor: locales.Messages.AppearanceContrast},
	{tab: "interface", label: locales.Messages.AppearanceAccent, anchor: locales.Messages.AppearanceAccent},
	{tab: "interface", label: locales.Messages.SettingsFonts, anchor: locales.Messages.SettingsFonts, shown: systemFontsListed},
	{tab: "interface", label: locales.Messages.SettingsFontInterface, anchor: locales.Messages.SettingsFontInterface, shown: systemFontsListed},
	{tab: "interface", label: locales.Messages.SettingsFontChat, anchor: locales.Messages.SettingsFontChat, shown: systemFontsListed},
	{tab: "interface", label: locales.Messages.SettingsFontMonospace, anchor: locales.Messages.SettingsFontMonospace, shown: systemFontsListed},
	{tab: "interface", label: locales.Messages.SettingsChatTextScale, anchor: locales.Messages.SettingsChatTextScale},
	{tab: "interface", label: locales.Messages.SettingsChatImageScale, anchor: locales.Messages.SettingsChatImageScale},
	{tab: "interface", label: locales.Messages.SettingsChatMessageGroupGap, anchor: locales.Messages.SettingsChatMessageGroupGap},
	{tab: "interface", label: locales.Messages.SettingsBackgroundAccountUnreadBadge, anchor: locales.Messages.SettingsBackgroundAccountUnreadBadge},
	{tab: "translation", label: locales.Messages.TranslationTitle},
	{tab: "translation", label: locales.Messages.TranslationEnable, anchor: locales.Messages.TranslationEnable},
	// The rows below the switch show only while translation is on.
	{tab: "translation", label: locales.Messages.TranslationDisplayMode, anchor: locales.Messages.TranslationEnable},
	{tab: "translation", label: locales.Messages.TranslationTarget, anchor: locales.Messages.TranslationEnable},
	{tab: "translation", label: locales.Messages.TranslationService, anchor: locales.Messages.TranslationEnable},
	{tab: "translation", label: locales.Messages.TranslationCacheRetention, anchor: locales.Messages.TranslationEnable},
	{tab: "transcription", label: locales.Messages.TranscriptionTitle},
	{tab: "transcription", label: locales.Messages.TranscriptionEnable, anchor: locales.Messages.TranscriptionEnable},
	{tab: "transcription", label: locales.Messages.TranscriptionLanguage, anchor: locales.Messages.TranscriptionEnable},
	{tab: "transcription", label: locales.Messages.TranscriptionAttachOnSend, anchor: locales.Messages.TranscriptionEnable},
	{tab: "transcription", label: locales.Messages.TranscriptionModels, anchor: locales.Messages.TranscriptionEnable},
	{tab: "storage", label: locales.Messages.TranscriptionCache, anchor: locales.Messages.TranscriptionCacheGroup},

	{tab: "account", label: locales.Messages.SettingsTabAccount},
	{tab: "account", label: locales.Messages.AccountGroupIdentityServer, anchor: locales.Messages.AccountGroupIdentityServer},
	{tab: "devices", label: locales.Messages.SettingsTabDevices},
	{tab: "server", label: locales.Messages.SettingsTabServer},

	{tab: "stickers", label: locales.Messages.SettingsTabStickers},

	{tab: "voice", label: locales.Messages.SettingsTabVoice},
	{tab: "voice", label: locales.Messages.SettingsCamera, anchor: locales.Messages.SettingsCameraDevice},
	{tab: "voice", label: locales.Messages.SettingsScreenSharing, anchor: locales.Messages.SettingsScreenSharing, shown: screencapture.Supported},
	{tab: "voice", label: locales.Messages.SettingsScreenAudio, anchor: locales.Messages.SettingsScreenAudio, shown: screenAudioSettingShown},
	{tab: "voice", label: locales.Messages.CallMicrophone, anchor: locales.Messages.SettingsVoiceDevices},
	{tab: "voice", label: locales.Messages.SettingsVoiceEcho, anchor: locales.Messages.SettingsVoiceEcho},
	{tab: "voice", label: locales.Messages.SettingsVoicePushToTalk, anchor: locales.Messages.SettingsVoiceInputMode, shown: hardwareKeyboard},
	{tab: "voice", label: locales.Messages.SettingsVoiceRingtone, anchor: locales.Messages.SettingsVoiceRingtone},
	{tab: "voice", label: locales.Messages.SettingsVoiceCues, anchor: locales.Messages.SettingsVoiceCues},
	{tab: "notifications", label: locales.Messages.SettingsTabNotifications},
	{tab: "notifications", label: locales.Messages.SettingsNotifShow, anchor: locales.Messages.SettingsNotifShow},
	{tab: "notifications", label: locales.Messages.SettingsNotifShowContent, anchor: locales.Messages.SettingsNotifShowContent},
	{tab: "notifications", label: locales.Messages.SettingsNotifPlaySound, anchor: locales.Messages.SettingsNotifPlaySound},
	{tab: "notifications", label: locales.Messages.SettingsNotifGroupPush, anchor: locales.Messages.SettingsNotifGroupPush, shown: pushSupported},
	{tab: "notifications", label: locales.Messages.SettingsNotifGroupBackground, anchor: locales.Messages.SettingsNotifGroupBackground, shown: backgroundControlSupported},

	{tab: "privacy", label: locales.Messages.SettingsTabPrivacy},
	{tab: "privacy", label: locales.Messages.SettingsSecurityGroupRoomKeys, anchor: locales.Messages.SettingsSecurityGroupRoomKeys},
	{tab: "privacy", label: locales.Messages.SettingsSecurityExportKeys, anchor: locales.Messages.SettingsSecurityExportKeys},
	{tab: "privacy", label: locales.Messages.SettingsSecurityImportKeys, anchor: locales.Messages.SettingsSecurityImportKeys},
	{tab: "privacy", label: locales.Messages.SettingsSecurityGroupRecovery, anchor: locales.Messages.SettingsSecurityGroupRecovery},
	{tab: "privacy", label: locales.Messages.SettingsSecurityGroupDevice, anchor: locales.Messages.SettingsSecurityGroupDevice},
	{tab: "privacy", label: locales.Messages.SettingsSecurityLocalCredentials, anchor: locales.Messages.SettingsSecurityLocalCredentials},
	{tab: "privacy", label: locales.Messages.SettingsSecurityGroupPassphrase, anchor: locales.Messages.SettingsSecurityLocalCredentials},
	{tab: "privacy", label: locales.Messages.SettingsSecurityLocalEncryption, anchor: locales.Messages.SettingsSecurityLocalEncryption},
	{tab: "privacy", label: locales.Messages.SettingsSecurityGroupStatus, anchor: locales.Messages.SettingsSecurityGroupStatus},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyPrivateReadReceipts, anchor: locales.Messages.SettingsPrivacyPrivateReadReceipts},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyTypingNotifications, anchor: locales.Messages.SettingsPrivacyTypingNotifications},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyGroupMedia, anchor: locales.Messages.SettingsPrivacyGroupMedia},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyNeverSendUnverified, anchor: locales.Messages.SettingsPrivacyNeverSendUnverified},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyURLPreviews, anchor: locales.Messages.SettingsPrivacyURLPreviews},
	// Previews in Encrypted Rooms shows only while Link Previews is on.
	{tab: "privacy", label: locales.Messages.SettingsPrivacyURLPreviewsEncrypted, anchor: locales.Messages.SettingsPrivacyURLPreviews},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyGroupDirectCalls, anchor: locales.Messages.SettingsPrivacyGroupDirectCalls},
	// Direct call options show only while Direct Calls is enabled.
	{tab: "privacy", label: locales.Messages.SettingsPrivacyDirectCallsPrefer, anchor: locales.Messages.SettingsPrivacyGroupDirectCalls},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyDirectCallsAlongside, anchor: locales.Messages.SettingsPrivacyGroupDirectCalls},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyDirectCallsRelay, anchor: locales.Messages.SettingsPrivacyGroupDirectCalls},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyBlockInvites, anchor: locales.Messages.SettingsPrivacyBlockInvites},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyGroupIgnored, anchor: locales.Messages.SettingsPrivacyGroupIgnored},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyIgnoredMessages, anchor: locales.Messages.SettingsPrivacyIgnoredMessages},
	{tab: "privacy", label: locales.Messages.SettingsPrivacyRedactReports, anchor: locales.Messages.SettingsPrivacyRedactReports},

	{tab: "storage", label: locales.Messages.SettingsTabStorage},
	{tab: "storage", label: locales.Messages.SettingsStorageCachedMedia, anchor: locales.Messages.SettingsStorageCachedMedia},
	{tab: "storage", label: locales.Messages.SettingsStorageCacheLimit, anchor: locales.Messages.SettingsStorageGroupCache},
	{tab: "storage", label: locales.Messages.SettingsStorageCacheRetention, anchor: locales.Messages.SettingsStorageCacheRetention},
	{tab: "storage", label: locales.Messages.SettingsStorageGroupHistory, anchor: locales.Messages.SettingsStorageGroupHistory},
	{tab: "storage", label: locales.Messages.SettingsStorageCachedMessages, anchor: locales.Messages.SettingsStorageCachedMessages},
	{tab: "storage", label: locales.Messages.SettingsStorageHistoryRetention, anchor: locales.Messages.SettingsStorageHistoryRetention},
	{tab: "storage", label: locales.Messages.NetworkProxyMode, anchor: locales.Messages.NetworkProxyMode},

	{tab: "development", label: locales.Messages.SettingsTabDevelopment, developer: true},
	{tab: "development", label: locales.Messages.SettingsDevAccountData, anchor: locales.Messages.SettingsDevAccountData, developer: true},
	{tab: "development", label: locales.Messages.SettingsDevLogLevel, anchor: locales.Messages.SettingsDevLogLevel, developer: true},
	{tab: "development", label: locales.Messages.SettingsAboutGroupDiagnostics, anchor: locales.Messages.SettingsAboutGroupDiagnostics, developer: true},

	{tab: "about", label: locales.Messages.SettingsTabAbout},
	{tab: "about", label: locales.Messages.SettingsAboutVersion, anchor: locales.Messages.SettingsAboutVersion},
	{tab: "about", label: locales.Messages.SettingsAboutLicense, anchor: locales.Messages.SettingsAboutLicense},
}

// settingsPlace names where on the settings tab is, for a search result: its
// section, and its subpage when it has one.
func settingsPlace(msgs locales.Messages, tab string) string {
	switch tab {
	case "translation":
		return msgs.SettingsTabGeneral() + " › " + msgs.TranslationTitle()
	case "transcription":
		return msgs.SettingsTabGeneral() + " › " + msgs.TranscriptionTitle()
	case "devices":
		return msgs.SettingsTabAccount() + " › " + msgs.SettingsTabDevices()
	case "server":
		return msgs.SettingsTabAccount() + " › " + msgs.SettingsTabServer()
	}
	for _, def := range settingsSections {
		if def.key == tab {
			return def.label(msgs)
		}
	}
	return ""
}

func settingsIcon(tab string) func() *core.SVG {
	switch tab {
	case "translation":
		return lucide.Languages
	case "transcription":
		return lucide.AudioLines
	case "devices":
		return lucide.MonitorSmartphone
	case "server":
		return lucide.Server
	}
	for _, def := range settingsSections {
		if def.key == tab {
			return def.icon
		}
	}
	return lucide.Settings
}

// paletteSettings are the settings the search palette opens.
func (a *App) paletteSettings(cx *core.Scope) []paletteAction {
	dev := a.developerMode.Get()
	msgs, en := locales.For(cx), locales.In("en")
	acts := make([]paletteAction, 0, len(settingsEntries))
	for i, e := range settingsEntries {
		if e.developer && !dev || e.shown != nil && !e.shown(cx) {
			continue
		}
		act := namedAction(cx, "setting-"+e.tab+"-"+e.label(en), e.label, settingsIcon(e.tab), func() { a.openSettingsEntry(locales.For(cx), settingsEntries[i]) })
		act.description = settingsPlace(msgs, e.tab)
		if place := settingsPlace(en, e.tab); place != act.description {
			act.keywords = append(act.keywords, place)
		}
		acts = append(acts, act)
	}
	return acts
}

// openSettingsEntry opens the settings at e, revealing its row titled in
// msgs, the language the app shows.
func (a *App) openSettingsEntry(msgs locales.Messages, e settingsEntry) {
	reveal := ""
	if e.anchor != nil {
		reveal = e.anchor(msgs)
	}
	a.settingsReveal.Set(reveal)
	a.openSettingsTab(e.tab)
}
