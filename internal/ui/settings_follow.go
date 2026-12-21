// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// followPrefs keeps the setting signals in step with the device preferences
// when settings.json or another part of the app changes them.
func (a *App) followPrefs(cx *core.Scope) {
	a.settingsRev = core.NewSignal(cx, uint64(0))
	if a.prefsStore == nil {
		return
	}
	a.followedPrefs = a.prefsStore.Get()
	stop := a.prefsStore.Subscribe(func(config.Preferences) {
		a.postToRoot(func(rootCx *core.Scope) { a.applyPrefs(rootCx, a.prefsStore.Get()) })
	})
	cx.Cleanup(stop)
	if a.overrides != nil {
		cx.Cleanup(a.overrides.Subscribe(func(config.Overrides) {
			a.postToRoot(func(*core.Scope) { a.settingsRev.Update(func(n uint64) uint64 { return n + 1 }) })
		}))
	}
}

// applyPrefs brings each setting signal to next where next changed it since
// the last call, or where settings.json sets it. It goes through the same
// setters the settings pages use, so each change has the same effects.
func (a *App) applyPrefs(cx *core.Scope, next config.Preferences) {
	last := a.followedPrefs
	a.followedPrefs = next
	a.settingsRev.Update(func(n uint64) uint64 { return n + 1 })
	moved := func(key string, changed bool) bool {
		return changed || a.prefsStore.Source(key) == config.SourceOverride
	}
	if a.appearance != nil && moved("appearance.style", next.Appearance != last.Appearance) && a.appearance.GetUntracked() != next.Appearance {
		a.setAppearance(cx, next.Appearance)
	}
	if a.lightScheme != nil && moved("appearance.light_scheme", next.LightScheme != last.LightScheme) && a.lightScheme.GetUntracked() != next.LightScheme {
		a.setScheme(false, next.LightScheme)
	}
	if a.darkScheme != nil && moved("appearance.dark_scheme", next.DarkScheme != last.DarkScheme) && a.darkScheme.GetUntracked() != next.DarkScheme {
		a.setScheme(true, next.DarkScheme)
	}
	if a.contrast != nil && moved("appearance.contrast", next.Contrast != last.Contrast) && a.contrast.GetUntracked() != next.Contrast {
		a.setContrast(next.Contrast)
	}
	if a.accentColor != nil && moved("appearance.accent", next.Accent != last.Accent) && a.accentColor.GetUntracked() != next.Accent {
		a.setAccentColor(next.Accent)
	}
	if a.language != nil && moved("appearance.language", next.Language != last.Language) && a.language.GetUntracked() != next.Language {
		a.setLanguage(cx, next.Language)
	}
	if a.sendKey != nil && moved("chat.send_key", next.SendKey != last.SendKey) && a.sendKey.GetUntracked() != next.SendKey {
		a.setSendKey(next.SendKey)
	}
	if a.publicRoomSearch != nil && moved("chat.public_room_search", next.PublicRoomSearch != last.PublicRoomSearch) && a.publicRoomSearch.GetUntracked() != next.PublicRoomSearch {
		a.setPublicRoomSearch(next.PublicRoomSearch)
	}
	if a.nameDisambiguation != nil && moved("chat.name_disambiguation", next.NoNameDisambiguation != last.NoNameDisambiguation) {
		a.setNameDisambiguation(!next.NoNameDisambiguation)
	}
	if a.interfaceScale != nil && moved("appearance.interface_scale", next.InterfaceScale != last.InterfaceScale) {
		a.setInterfaceScale(next.InterfaceScale)
	}
	if a.chatTextScale != nil && moved("chat.text_scale", next.ChatTextScale != last.ChatTextScale) {
		a.setChatTextScale(next.ChatTextScale)
	}
	if a.chatImageScale != nil && moved("chat.image_scale", next.ChatImageScale != last.ChatImageScale) {
		a.setChatImageScale(next.ChatImageScale)
	}
	if a.chatMessageGroupGap != nil && moved("chat.message_group_gap", next.ChatMessageGroupGap != last.ChatMessageGroupGap) {
		a.setChatMessageGroupGap(next.ChatMessageGroupGap)
	}
	if a.uiFontFamily != nil && moved("fonts.interface", next.FontFamily != last.FontFamily) {
		a.setUIFontFamily(next.FontFamily)
	}
	if a.chatFontFamily != nil && moved("fonts.chat", next.ChatFontFamily != last.ChatFontFamily) {
		a.setChatFontFamily(next.ChatFontFamily)
	}
	if a.monoFontFamily != nil && moved("fonts.monospace", next.MonoFontFamily != last.MonoFontFamily) {
		a.setMonoFontFamily(next.MonoFontFamily)
	}
	if a.mediaCacheMB != nil && moved("storage.media_cache_mb", next.MediaCacheMB != last.MediaCacheMB) && a.mediaCacheMB.GetUntracked() != next.MediaCacheMB {
		a.setMediaCacheMB(next.MediaCacheMB)
	}
	if a.mediaCacheMaxAgeDays != nil && moved("storage.media_cache_max_age_days", next.MediaCacheMaxAgeDays != last.MediaCacheMaxAgeDays) && a.mediaCacheMaxAgeDays.GetUntracked() != next.MediaCacheMaxAgeDays {
		a.setMediaCacheMaxAgeDays(next.MediaCacheMaxAgeDays)
	}
	if a.historyMaxAgeDays != nil && moved("storage.history_max_age_days", next.HistoryMaxAgeDays != last.HistoryMaxAgeDays) && a.historyMaxAgeDays.GetUntracked() != next.HistoryMaxAgeDays {
		a.setHistoryMaxAgeDays(next.HistoryMaxAgeDays)
	}
	if a.keepSentMedia != nil && moved("storage.keep_sent_media", next.KeepSentMedia != last.KeepSentMedia) && a.keepSentMedia.GetUntracked() != next.KeepSentMedia {
		a.setKeepSentMedia(next.KeepSentMedia)
	}
	if a.memoryLimitEnabled != nil && (a.memoryLimitEnabled.GetUntracked() != next.MemoryLimitEnabled || a.memoryLimitMB.GetUntracked() != next.MemoryLimitMB) {
		a.memoryLimitEnabled.Set(next.MemoryLimitEnabled)
		a.memoryLimitMB.Set(next.MemoryLimitMB)
		applyGoMemoryLimit(next.MemoryLimitEnabled, next.MemoryLimitMB)
	}
	if a.memoryCacheMB != nil {
		a.applyMediaMemory(next.EffectiveMemoryCacheMB(), next.MemoryCacheItems)
	}
	if a.idleReclaimEnabled != nil && moved("developer.memory.idle_reclaim", next.NoIdleReclaim != last.NoIdleReclaim) && a.idleReclaimEnabled.GetUntracked() == next.NoIdleReclaim {
		a.setIdleReclaim(!next.NoIdleReclaim)
	}
	if a.developerMode != nil && moved("developer.enabled", next.DeveloperMode != last.DeveloperMode) && a.developerMode.GetUntracked() != next.DeveloperMode {
		a.setDeveloperMode(next.DeveloperMode)
	}
	if a.showProperties != nil && moved("developer.properties", next.ShowProperties != last.ShowProperties) && a.showProperties.GetUntracked() != next.ShowProperties {
		a.setShowProperties(next.ShowProperties)
	}
	if a.logLevel != nil && moved("developer.log_level", next.LogLevel != last.LogLevel) {
		level, err := zerolog.ParseLevel(next.LogLevel)
		if next.LogLevel == "" || err != nil {
			level = zerolog.InfoLevel
		}
		if a.logLevel.GetUntracked() != level {
			a.setLogLevel(level)
		}
	}
	if a.keepIdentifiersInReports != nil && moved("privacy.redact_reports", next.KeepIdentifiersInReports != last.KeepIdentifiersInReports) && a.keepIdentifiersInReports.GetUntracked() != next.KeepIdentifiersInReports {
		a.setRedactReports(!next.KeepIdentifiersInReports)
	}
	if a.hideBackgroundAccountUnreadBadge != nil && moved("accounts.background_unread_badge", next.HideBackgroundAccountUnreadBadge != last.HideBackgroundAccountUnreadBadge) && a.hideBackgroundAccountUnreadBadge.GetUntracked() != next.HideBackgroundAccountUnreadBadge {
		a.setShowBackgroundAccountUnreadBadge(!next.HideBackgroundAccountUnreadBadge)
	}
	if a.proxyPrefs != nil && !next.Proxy.Equal(last.Proxy) && !next.Proxy.Equal(a.proxyPrefs.GetUntracked()) {
		var password string
		if next.Proxy.Mode == config.ProxyModeManual && next.Proxy.CredentialID != "" {
			if store := a.proxySecretStore(); store != nil {
				password, _, _ = store.Get(next.Proxy.CredentialID)
			}
		}
		a.applyProxy(next.Proxy, password)
	}
	if a.callPrefs != nil && a.callPrefs.GetUntracked() != next.Calls && (next.Calls != last.Calls || a.anyOverridden("calls.")) {
		a.applyCallPrefs(next.Calls)
	}
	if a.update.autoCheck != nil && moved("updates.check", next.NoUpdateChecks != last.NoUpdateChecks) && a.update.autoCheck.GetUntracked() == next.NoUpdateChecks {
		a.setUpdateAutoCheck(!next.NoUpdateChecks)
	}
	if a.translationPrefs != nil && !reflect.DeepEqual(next.Translation, last.Translation) {
		// The translation pages set the shown preferences as they save; only a
		// change from elsewhere still differs here.
		want, shown := a.effectiveTranslationPrefs(), a.translationPrefs.GetUntracked()
		modeOnly := shown
		modeOnly.DisplayMode = want.DisplayMode
		switch {
		case reflect.DeepEqual(want, shown):
		case reflect.DeepEqual(want, modeOnly):
			a.translationPrefs.Set(want)
		default:
			a.applyTranslationPrefs(want)
		}
	}
}

// anyOverridden reports whether settings.json sets a device setting whose
// key starts with prefix.
func (a *App) anyOverridden(prefix string) bool {
	for _, s := range config.SettingsIn(config.ScopeDevice) {
		if len(s.Key) >= len(prefix) && s.Key[:len(prefix)] == prefix && a.prefsStore.Source(s.Key) == config.SourceOverride {
			return true
		}
	}
	return false
}

// settingSource reports where the setting key's value comes from, for the
// device or the active account, and tracks changes to it.
func (a *App) settingSource(key string) config.SettingSource {
	if a.settingsRev != nil {
		_ = a.settingsRev.Get()
	}
	s, ok := config.LookupSetting(key)
	if !ok {
		return config.SourceDefault
	}
	if s.Scope == config.ScopeAccount {
		if a.accountSnapshot != nil {
			_ = a.accountSnapshot.Get()
		}
		return a.accountPrefs().Source(key)
	}
	return a.prefsStore.Source(key)
}

// settingLocked reports whether settings.json sets key, so it cannot be
// changed here.
func (a *App) settingLocked(key string) bool {
	return a.settingSource(key) == config.SourceOverride
}

// settingValue reads the setting st, for the device or the active account,
// and tracks changes to it.
func (a *App) settingValue(st config.Setting) jsontext.Value {
	if st.Scope == config.ScopeAccount {
		if a.accountSnapshot != nil {
			_ = a.accountSnapshot.Get()
		}
		v, _ := a.accountPrefs().Value(st.Key)
		return v
	}
	if a.settingsRev != nil {
		_ = a.settingsRev.Get()
	}
	v, _ := a.prefsStore.Value(st.Key)
	return v
}

// settingValueText shows a setting's value: on or off, a number, a name,
// or compact JSON.
func settingValueText(cx *core.Scope, st config.Setting, raw jsontext.Value) string {
	if raw == nil {
		return ""
	}
	switch st.Kind {
	case config.SettingBool:
		if string(raw) == "true" {
			return locales.SettingOn(cx)
		}
		return locales.SettingOff(cx)
	case config.SettingString, config.SettingEnum:
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if s == "" {
				return locales.SettingEmpty(cx)
			}
			return s
		}
	case config.SettingStrings:
		var list []string
		if json.Unmarshal(raw, &list) == nil {
			if len(list) == 0 {
				return locales.SettingEmpty(cx)
			}
			return strings.Join(list, ", ")
		}
	case config.SettingJSON:
		v := raw.Clone()
		if v.Compact() == nil {
			if s := string(v); s == "{}" || s == "[]" || s == "null" {
				return locales.SettingEmpty(cx)
			}
			return string(v)
		}
	}
	return string(raw)
}

// lockIcon marks a setting settings.json sets.
func (a *App) lockIcon(cx *core.Scope) core.Node {
	return core.View{
		Tooltip:   a.tooltipFunc(func() string { return locales.SettingLocked(cx) }),
		LabelFunc: func() string { return locales.SettingLocked(cx) },
		Children: []core.Node{core.Icon{
			SVG: lucide.Lock(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
			},
		}},
	}
}

// lockedSettingRow stands in for a row whose setting settings.json sets: it
// names the setting and its value, with a lock where the control was. With
// no title, the group names the setting and the row shows the value.
func (a *App) lockedSettingRow(cx *core.Scope, title, value func() string) core.Node {
	if title == nil {
		title, value = value, nil
	}
	return a.adwActionRowFunc(cx, title, value, adwRowTrailingIcon(a.lockIcon(cx)), nil)
}

// lockable shows row, or a locked row in its place while settings.json sets
// key.
func (a *App) lockable(cx *core.Scope, key string, title, value func() string, row core.Node) core.Node {
	return core.Show{
		When: func() bool { return a.settingLocked(key) },
		Then: func(cx *core.Scope) core.Node { return a.lockedSettingRow(cx, title, value) },
		Else: func(*core.Scope) core.Node { return row },
	}
}

// settingText is the shown value of the setting key, tracking changes.
func (a *App) settingText(cx *core.Scope, key string) string {
	st, ok := config.LookupSetting(key)
	if !ok {
		return ""
	}
	return settingValueText(cx, st, a.settingValue(st))
}

// lockableSwitch is lockable for a switch row titled title, showing the
// setting as on or off.
func (a *App) lockableSwitch(cx *core.Scope, key string, row core.Node, title func() string) core.Node {
	return a.lockable(cx, key, title, func() string { return a.settingText(cx, key) }, row)
}

// activeToggleLabel is the label of the active option, for a locked row.
func activeToggleLabel(opts []adwToggleOption) func() string {
	return func() string {
		for _, o := range opts {
			if o.Active != nil && o.Active() && o.LabelFunc != nil {
				return o.LabelFunc()
			}
		}
		return ""
	}
}

// adwSettingComboRow is adwComboRowFunc for the setting key, locked while
// settings.json sets it.
func (a *App) adwSettingComboRow(cx *core.Scope, key string, title, value func() string, disabled func() bool, testID string, items ...core.Node) core.Node {
	return a.lockable(cx, key, title, value, a.adwComboRowFunc(cx, title, value, disabled, testID, items...))
}
