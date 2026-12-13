// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/translation/providers"
)

var translationProviderGroups = [][]string{
	{providers.GoogleWebID, providers.MicrosoftEdgeID},
	{providers.GoogleCloudID, providers.AzureTranslatorID, providers.DeepLID, providers.DeepLXID},
	{providers.OllamaID, providers.LMStudioID, providers.OpenAICompatibleID},
}

func isConfigurableTranslationProvider(kind string) bool {
	return kind != providers.GoogleWebID && kind != providers.MicrosoftEdgeID
}

func (a *App) saveTranslationPrefs(change func(*config.TranslationPrefs)) {
	snapshot := a.prefsStore.Save(func(prefs *config.Preferences) { change(&prefs.Translation) })
	a.cancelTranslations()
	if a.translator != nil {
		a.translator.Close()
	}
	a.configureTranslator(snapshot.Translation)
	a.translationPrefs.Set(snapshot.Translation)
	for _, signal := range a.translations {
		signal.Set(messageTranslation{})
	}
}

func (a *App) saveTranslationDisplayMode(mode config.TranslationDisplayMode) {
	snapshot := a.prefsStore.Save(func(prefs *config.Preferences) {
		prefs.Translation.DisplayMode = mode
	})
	a.translationPrefs.Set(snapshot.Translation)
}

func (a *App) selectTranslationProvider(id string) {
	a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) {
		prefs.DefaultProvider = id
		for i := range prefs.Providers {
			prefs.Providers[i].Enabled = prefs.Providers[i].ID == id
		}
	})
}

func (a *App) savedTranslationProviderPrefs(id string) config.TranslationProviderPrefs {
	for _, item := range a.translationPrefs.GetUntracked().Providers {
		if item.ID == id {
			return item
		}
	}
	return config.TranslationProviderPrefs{ID: id, Kind: id}
}

func (s *settingsState) translationPage(cx *core.Scope) core.Node {
	a := s.app
	activeProvider := core.NewMemo(cx, a.defaultTranslationProvider)

	providerItems := make([]core.Node, 0, 12)
	for groupIdx, group := range translationProviderGroups {
		if groupIdx > 0 {
			providerItems = append(providerItems, a.adwContextMenuSeparator())
		}
		for _, id := range group {
			providerID := id
			providerItems = append(providerItems, a.adwContextMenuRadioItemFunc(
				nil,
				func() string { return a.translationProviderName(cx, providerID) },
				func() bool { return activeProvider.Get() == providerID },
				func() { a.selectTranslationProvider(providerID) },
			))
		}
	}

	targetItems := a.translationLanguageMenuItems(
		func() string { return a.translationPrefs.Get().TargetLanguage },
		func() string { return locales.TranslationFollowLanguage(cx) },
		func(code string) {
			a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.TargetLanguage = code })
		},
	)

	const defaultRetentionSeconds = 7 * 24 * 3600
	retentionChoices := []struct {
		seconds int
		label   func(*core.Scope) string
	}{
		{3600, locales.TranslationHour},
		{24 * 3600, locales.TranslationDay},
		{defaultRetentionSeconds, locales.TranslationWeek},
		{30 * 24 * 3600, locales.TranslationMonth},
	}
	retentionItems := make([]core.Node, 0, len(retentionChoices))
	for _, choice := range retentionChoices {
		c := choice
		retentionItems = append(retentionItems, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return c.label(cx) },
			func() bool {
				value := a.translationPrefs.Get().CacheRetentionSeconds
				if value == 0 {
					value = defaultRetentionSeconds
				}
				return value == c.seconds
			},
			func() {
				a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.CacheRetentionSeconds = c.seconds })
			},
		))
	}

	modeChoices := []struct {
		mode  config.TranslationDisplayMode
		label func(*core.Scope) string
	}{
		{config.TranslationDisplayReplace, locales.TranslationModeReplace},
		{config.TranslationDisplayBilingual, locales.TranslationModeBilingual},
	}
	modeItems := make([]core.Node, 0, len(modeChoices))
	for _, choice := range modeChoices {
		c := choice
		modeItems = append(modeItems, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return c.label(cx) },
			func() bool { return a.translationDisplayMode() == c.mode },
			func() { a.saveTranslationDisplayMode(c.mode) },
		))
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationTitle(cx) }, func() string { return locales.TranslationPrivacy(cx) },
				a.adwSwitchRowFunc(cx, func() string { return locales.TranslationEnable(cx) }, nil,
					func() bool { return a.translationPrefs.Get().Enabled },
					nil,
					func(on bool) { a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.Enabled = on }) },
				),
				a.adwComboRowFunc(cx,
					func() string { return locales.TranslationDisplayMode(cx) },
					func() string {
						if a.translationDisplayMode() == config.TranslationDisplayBilingual {
							return locales.TranslationModeBilingual(cx)
						}
						return locales.TranslationModeReplace(cx)
					},
					nil,
					"translation-display-mode",
					modeItems...,
				),
				a.adwComboRowFunc(cx,
					func() string { return locales.TranslationTarget(cx) },
					func() string {
						if code := a.translationPrefs.Get().TargetLanguage; code != "" {
							return translationLanguageLabel(code)
						}
						return locales.TranslationFollowLanguage(cx)
					},
					nil,
					"translation-target-language",
					targetItems...,
				),
			),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationService(cx) }, nil,
				core.View{
					Children: []core.Node{
						a.adwDropdownMenu(
							core.Style{Width: core.Pct(100)},
							core.AlignEnd,
							func() string { return locales.TranslationService(cx) },
							"translation-default-provider",
							core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Width:          core.Pct(100),
										MinHeight:      core.Pt(48),
										Padding:        edgesXY(14, 10),
										Gap:            12,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
										Active:         &core.Style{Background: p.ActiveBG},
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return a.translationProviderName(cx, activeProvider.Get()) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:   1,
												FlexShrink: core.Shrink(1),
												FontSize:   14,
												FontWeight: core.FontWeightMedium,
												Color:      a.palette().Text,
											}
										},
									},
									core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 15, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
										},
									},
								},
							},
							providerItems...,
						),
						core.Dynamic(func(rowCx *core.Scope) core.Node {
							id := activeProvider.Get()
							if isConfigurableTranslationProvider(a.savedTranslationProviderPrefs(id).Kind) {
								return core.Group{}
							}
							return core.Group{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{Height: core.Pt(1), Background: a.palette().Hairline}
									},
								},
								s.translationZeroConfigTestRow(rowCx, id),
							}
						}),
					},
				},
			),
			core.Dynamic(func(cfgCx *core.Scope) core.Node {
				id := activeProvider.Get()
				prefs := a.savedTranslationProviderPrefs(id)
				if !isConfigurableTranslationProvider(prefs.Kind) {
					return core.Group{}
				}
				return s.translationProviderConfig(cfgCx, prefs)
			}),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationCacheGroup(cx) }, nil,
				a.adwSwitchRowFunc(cx, func() string { return locales.TranslationCache(cx) }, nil,
					func() bool { return a.translationPrefs.Get().CacheEnabled },
					nil,
					func(on bool) {
						if !on && a.translationCache != nil {
							a.translationCache.ClearTranslations()
						}
						a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.CacheEnabled = on })
					},
				),
				a.adwComboRowFunc(cx,
					func() string { return locales.TranslationCacheRetention(cx) },
					func() string {
						switch a.translationPrefs.Get().CacheRetentionSeconds {
						case 300:
							return locales.TranslationFiveMinutes(cx)
						case 1800:
							return locales.TranslationThirtyMinutes(cx)
						case 3600:
							return locales.TranslationHour(cx)
						case 24 * 3600:
							return locales.TranslationDay(cx)
						case 30 * 24 * 3600:
							return locales.TranslationMonth(cx)
						default:
							return locales.TranslationWeek(cx)
						}
					},
					func() bool { return !a.translationPrefs.Get().CacheEnabled },
					"translation-retention",
					retentionItems...,
				),
				a.adwActionRowFunc(cx,
					func() string { return locales.TranslationCacheClear(cx) },
					nil,
					withTestID(
						a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonDestructive, func() {
							a.clearTranslationCache()
							a.showToast(locales.TranslationCacheCleared(cx))
						}),
						"translation-clear-cache",
					),
					nil,
				),
			),
		},
	}
}
