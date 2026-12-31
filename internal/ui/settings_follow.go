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
	"crychic/internal/matrix"

	"crychic/internal/theme"
)

// initPrefs shows the device's preferences and a memo of each setting the
// interface reads.
func (a *App) initPrefs(cx *core.Scope) {
	a.prefs = core.NewSignalFunc(cx, a.prefsStore.Get(), nil)
	a.proxyApplied = a.prefs.GetUntracked().Proxy
	a.accentPreview = core.NewSignal[*config.AccentChoice](cx, nil)

	a.appearance = prefMemo(cx, a, func(p config.Preferences) config.AppearanceMode { return p.Appearance })
	a.lightScheme = prefMemo(cx, a, func(p config.Preferences) string { return p.LightScheme })
	a.darkScheme = prefMemo(cx, a, func(p config.Preferences) string { return p.DarkScheme })
	a.contrast = prefMemo(cx, a, func(p config.Preferences) config.Contrast { return p.Contrast })
	a.accentColor = core.NewMemo(cx, func() config.AccentChoice {
		if preview := a.accentPreview.Get(); preview != nil {
			return *preview
		}
		return a.prefs.Get().Accent
	})
	a.language = prefMemo(cx, a, func(p config.Preferences) string { return p.Language })
	a.sendKey = prefMemo(cx, a, func(p config.Preferences) config.SendKeyMode { return p.SendKey })
	a.publicRoomSearch = prefMemo(cx, a, func(p config.Preferences) config.PublicRoomSearchMode { return p.PublicRoomSearch })
	a.nameDisambiguation = prefMemo(cx, a, func(p config.Preferences) bool { return !p.NoNameDisambiguation })
	a.autoSpacing = prefMemo(cx, a, func(p config.Preferences) bool { return p.AutoSpacing })
	a.showJoinLeaves = prefMemo(cx, a, func(p config.Preferences) bool { return !p.HideJoinLeaves })
	a.showDeletedMessages = prefMemo(cx, a, func(p config.Preferences) bool { return !p.HideDeletedMessages })
	a.interfaceScale = prefMemo(cx, a, func(p config.Preferences) int { return p.InterfaceScale })
	a.chatTextScale = prefMemo(cx, a, func(p config.Preferences) int { return p.ChatTextScale })
	a.chatImageScale = prefMemo(cx, a, func(p config.Preferences) int { return p.ChatImageScale })
	a.chatMessageGroupGap = prefMemo(cx, a, func(p config.Preferences) int { return p.ChatMessageGroupGap })
	a.uiFontFamily = prefMemo(cx, a, func(p config.Preferences) string { return p.FontFamily })
	a.chatFontFamily = prefMemo(cx, a, func(p config.Preferences) string { return p.ChatFontFamily })
	a.monoFontFamily = prefMemo(cx, a, func(p config.Preferences) string { return p.MonoFontFamily })
	a.proxyPrefs = core.NewMemoFunc(cx, func() config.ProxyPrefs { return a.prefs.Get().Proxy }, config.ProxyPrefs.Equal)
	a.mediaCacheMB = prefMemo(cx, a, func(p config.Preferences) int { return p.MediaCacheMB })
	a.mediaCacheMaxAgeDays = prefMemo(cx, a, func(p config.Preferences) int { return p.MediaCacheMaxAgeDays })
	a.historyMaxAgeDays = prefMemo(cx, a, func(p config.Preferences) int { return p.HistoryMaxAgeDays })
	a.keepSentMedia = prefMemo(cx, a, func(p config.Preferences) bool { return p.KeepSentMedia })
	a.memoryCacheMB = prefMemo(cx, a, func(p config.Preferences) int { return p.EffectiveMemoryCacheMB() })
	a.memoryCacheItems = prefMemo(cx, a, func(p config.Preferences) int { return p.MemoryCacheItems })
	a.memoryLimitEnabled = prefMemo(cx, a, func(p config.Preferences) bool { return p.MemoryLimitEnabled })
	a.memoryLimitMB = prefMemo(cx, a, func(p config.Preferences) int { return p.MemoryLimitMB })
	a.idleReclaimEnabled = prefMemo(cx, a, func(p config.Preferences) bool { return !p.NoIdleReclaim })
	a.developerMode = prefMemo(cx, a, func(p config.Preferences) bool { return p.DeveloperMode })
	a.showProperties = prefMemo(cx, a, func(p config.Preferences) bool { return p.ShowProperties })
	a.keepIdentifiersInReports = prefMemo(cx, a, func(p config.Preferences) bool { return p.KeepIdentifiersInReports })
	a.hideBackgroundAccountUnreadBadge = prefMemo(cx, a, func(p config.Preferences) bool { return p.HideBackgroundAccountUnreadBadge })
	a.callPrefs = prefMemo(cx, a, func(p config.Preferences) config.CallPrefs { return p.Calls })
}

func prefMemo[T comparable](cx *core.Scope, a *App, pick func(config.Preferences) T) *core.Memo[T] {
	return core.NewMemo(cx, func() T { return pick(a.prefs.Get()) })
}

// onPrefChange runs apply when get's value changes, wherever the change comes
// from. What starts the app applies the first value.
func onPrefChange[T comparable](cx *core.Scope, get func() T, apply func(T)) {
	shown := core.Untracked(cx, get)
	core.Watch(cx, get, func(v T) {
		if v != shown {
			shown = v
			apply(v)
		}
	})
}

// savePrefs changes the device's preferences, saves them and shows them.
func (a *App) savePrefs(change func(*config.Preferences)) {
	next := a.prefsStore.Save(change)
	if a.prefs != nil {
		a.publishPrefs(next)
	}
}

func (a *App) publishPrefs(next config.Preferences) {
	changed := next.InterfaceScale != a.prefs.GetUntracked().InterfaceScale
	a.prefs.Set(next)
	if changed {
		// The interface reads the scale as it builds, which the signal starts.
		a.applyInterfaceScale(next.InterfaceScale, next.ChatMessageGroupGap)
	}
}

// followPrefs shows preferences that settings.json or another part of the app
// changes, and passes changes on to what lives outside the interface.
func (a *App) followPrefs(cx *core.Scope) {
	refresh := func() { a.postToRoot(func(*core.Scope) { a.publishPrefs(a.prefsStore.Get()) }) }
	cx.Cleanup(a.prefsStore.Subscribe(func(config.Preferences) { refresh() }))
	if a.overrides != nil {
		// Where a setting comes from can change without its value.
		cx.Cleanup(a.overrides.Subscribe(func(config.Overrides) { refresh() }))
	}

	onPrefChange(cx, a.appearance.Get, func(mode config.AppearanceMode) { cx.SetAppearance(coreAppearance(mode)) })
	onPrefChange(cx, a.language.Get, cx.SetLocale)
	onPrefChange(cx, func() config.AccentChoice { return a.prefs.Get().Accent }, func(config.AccentChoice) { a.accentPreview.Set(nil) })
	onPrefChange(cx, func() string { return a.prefs.Get().LogLevel }, func(name string) {
		level, err := zerolog.ParseLevel(name)
		if name == "" || err != nil {
			level = zerolog.InfoLevel
		}
		a.applyLogLevel(level)
	})
	type memoryLimit struct {
		enabled bool
		mb      int
	}
	onPrefChange(cx, func() memoryLimit { return memoryLimit{a.memoryLimitEnabled.Get(), a.memoryLimitMB.Get()} }, func(l memoryLimit) {
		applyGoMemoryLimit(l.enabled, l.mb)
	})
	core.WatchFunc(cx, a.proxyPrefs.Get, config.ProxyPrefs.Equal, func(next config.ProxyPrefs) {
		if next.Equal(a.proxyApplied) {
			return
		}
		var password string
		if next.Mode == config.ProxyModeManual && next.CredentialID != "" {
			if store := a.proxySecretStore(); store != nil {
				password, _, _ = store.Get(next.CredentialID)
			}
		}
		a.applyProxy(next, password)
	})
	core.WatchFunc(cx, func() config.TranslationPrefs { return a.prefs.Get().Translation }, func(x, y config.TranslationPrefs) bool { return reflect.DeepEqual(x, y) }, func(config.TranslationPrefs) {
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
	})
	core.Watch(cx, func() config.TranscriptionPrefs { return a.prefs.Get().Transcription }, func(next config.TranscriptionPrefs) {
		want := next.Normalize()
		if a.transcriptionPrefs != nil && a.transcriptionPrefs.GetUntracked() == want {
			return
		}
		a.applyTranscriptionPrefs(want)
	})
	a.followServicePrefs(cx)
}

// followServicePrefs passes storage and sync settings to the Matrix service
// where there is no account manager, which follows them itself.
func (a *App) followServicePrefs(cx *core.Scope) {
	service := func(apply func(*matrix.Service)) {
		if a.accounts == nil && a.matrix != nil {
			apply(a.matrix)
		}
	}
	type mediaMemory struct{ mb, items int }
	onPrefChange(cx, func() mediaMemory { return mediaMemory{a.memoryCacheMB.Get(), a.memoryCacheItems.Get()} }, func(m mediaMemory) {
		service(func(svc *matrix.Service) { svc.SetMediaMemoryLimits(m.items, int64(m.mb)<<20) })
	})
	onPrefChange(cx, a.mediaCacheMB.Get, func(mb int) {
		service(func(svc *matrix.Service) { svc.SetMediaCacheMaxBytes(config.MediaCacheBytes(mb)) })
	})
	onPrefChange(cx, a.mediaCacheMaxAgeDays.Get, func(days int) {
		service(func(svc *matrix.Service) { svc.SetMediaCacheMaxAge(config.MediaCacheMaxAge(days)) })
	})
	onPrefChange(cx, a.historyMaxAgeDays.Get, func(days int) {
		service(func(svc *matrix.Service) { svc.SetHistoryMaxAge(config.HistoryMaxAge(days)) })
	})
	onPrefChange(cx, a.keepSentMedia.Get, func(keep bool) {
		service(func(svc *matrix.Service) { svc.SetKeepSentMedia(keep) })
	})
	onPrefChange(cx, a.nameDisambiguation.Get, func(on bool) {
		service(func(svc *matrix.Service) { go svc.SetNameDisambiguation(on) })
	})
	type previewFilters struct{ hideJoinLeaves, hideDeleted bool }
	onPrefChange(cx, func() previewFilters {
		return previewFilters{!a.showJoinLeaves.Get(), !a.showDeletedMessages.Get()}
	}, func(f previewFilters) {
		service(func(svc *matrix.Service) { svc.SetPreviewFilters(f.hideJoinLeaves, f.hideDeleted) })
	})
}

// settingSource reports where the setting key's value comes from, for the
// device or the active account, and tracks changes to it.
func (a *App) settingSource(key string) config.SettingSource {
	if a.prefs != nil {
		a.prefs.Get()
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
	if a.prefs != nil {
		a.prefs.Get()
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
			SVG:   lucide.Lock(),
			Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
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
func (a *App) adwSettingComboRow(cx *core.Scope, key string, title, value func() string, disabled func() bool, testID string, items ...dropdownItem) core.Node {
	return a.lockable(cx, key, title, value, a.adwComboRowFunc(cx, title, value, disabled, testID, items...))
}

func (a *App) groupedSettingComboRow(cx *core.Scope, key string, title, value func() string, testID string, items ...core.Node) core.Node {
	return a.lockable(cx, key, title, value, a.groupedComboRow(cx, title, value, testID, items...))
}
