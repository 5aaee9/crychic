// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/translation/providers"
)

var appleTranslateAvailable = providers.AppleTranslateAvailable

func availableTranslationProviderGroups() [][]string {
	builtin := []string{providers.OfflineID, providers.GoogleWebID, providers.MicrosoftEdgeID}
	if appleTranslateAvailable() {
		builtin = []string{providers.AppleTranslateID, providers.OfflineID, providers.GoogleWebID, providers.MicrosoftEdgeID}
	}
	return [][]string{
		builtin,
		{providers.GoogleCloudID, providers.AzureTranslatorID, providers.DeepLID, providers.DeepLXID},
		{providers.OllamaID, providers.LMStudioID, providers.OpenAICompatibleID},
	}
}

func isConfigurableTranslationProvider(kind string) bool {
	return kind != providers.GoogleWebID && kind != providers.MicrosoftEdgeID && kind != providers.AppleTranslateID && kind != providers.OfflineID
}

func (a *App) saveTranslationPrefs(change func(*config.TranslationPrefs)) {
	a.prefsStore.Save(func(prefs *config.Preferences) { change(&prefs.Translation) })
	effective := a.effectiveTranslationPrefs()
	a.cancelTranslations()
	if a.translator != nil {
		a.translator.Close()
	}
	a.configureTranslator(effective)
	a.translationPrefs.Set(effective)
	for _, signal := range a.translations {
		signal.Set(messageTranslation{})
	}
}

func (a *App) saveTranslationDisplayMode(mode config.TranslationDisplayMode) {
	a.prefsStore.Save(func(prefs *config.Preferences) {
		prefs.Translation.DisplayMode = mode
	})
	a.translationPrefs.Set(a.effectiveTranslationPrefs())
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

func (s *settingsState) translationSummary(cx *core.Scope) string {
	if s.app.translationPrefs == nil || !s.app.translationPrefs.Get().Enabled {
		return locales.TranslationStatusOff(cx)
	}
	return s.app.translationServiceSummary(cx)
}

func (a *App) translationServiceSummary(cx *core.Scope) string {
	id := a.defaultTranslationProvider()
	name := a.translationProviderName(cx, id)
	for _, item := range a.translationPrefs.Get().Providers {
		if item.ID == id {
			kind := item.Kind
			if kind == "" {
				kind = item.ID
			}
			if model := strings.TrimSpace(item.Model); isLLMTranslationKind(kind) && model != "" {
				return name + " · " + model
			}
			break
		}
	}
	return name
}

func (s *settingsState) translationPage(cx *core.Scope) core.Node {
	a := s.app
	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
			},
		}
	}

	targetItems := a.translationLanguageMenuItems(
		func() string { return a.translationPrefs.Get().TargetLanguage },
		func() string { return locales.TranslationFollowLanguage(cx) },
		func(code string) {
			a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.TargetLanguage = code })
		},
	)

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
			a.adwPreferencesGroupFunc(cx, nil, nil,
				core.View{
					Children: []core.Node{
						withTestID(
							a.adwSwitchRowFunc(cx, func() string { return locales.TranslationEnable(cx) }, nil,
								func() bool { return a.translationPrefs.Get().Enabled },
								nil,
								func(on bool) { a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.Enabled = on }) },
							),
							"translation-enable-row",
						),
						core.Show{
							When: func() bool { return a.translationPrefs.Get().Enabled },
							Then: func(optCx *core.Scope) core.Node {
								return core.Group{
									hairline(),
									a.adwComboRowFunc(optCx,
										func() string { return locales.TranslationDisplayMode(optCx) },
										func() string {
											if a.translationDisplayMode() == config.TranslationDisplayBilingual {
												return locales.TranslationModeBilingual(optCx)
											}
											return locales.TranslationModeReplace(optCx)
										},
										nil,
										"translation-display-mode",
										modeItems...,
									),
									hairline(),
									a.adwComboRowFunc(optCx,
										func() string { return locales.TranslationTarget(optCx) },
										func() string {
											if code := a.translationPrefs.Get().TargetLanguage; code != "" {
												return translationLanguageLabel(code)
											}
											return locales.TranslationFollowLanguage(optCx)
										},
										nil,
										"translation-target-language",
										targetItems...,
									),
									hairline(),
									withTestID(
										a.adwActionRowFunc(optCx,
											func() string { return locales.TranslationService(optCx) },
											func() string { return a.translationServiceSummary(optCx) },
											adwRowTrailingIcon(core.Icon{
												SVG:       lucide.ChevronRight(),
												StyleFunc: func() core.Style { return core.Style{FontSize: 15, Color: a.roles().TextSecondary} },
											}),
											func() { s.pushSubpage("translation-service") },
										),
										"translation-service-row",
									),
								}
							},
						},
					},
				},
			),
		},
	}
}

func (s *settingsState) translationServicePage(cx *core.Scope) core.Node {
	a := s.app
	activeProvider := core.NewMemo(cx, a.defaultTranslationProvider)
	offlineInventoryRev := core.NewSignal(cx, 0)

	providerItems := make([]core.Node, 0, 12)
	for groupIdx, group := range availableTranslationProviderGroups() {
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

	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
				Children: []core.Node{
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
											p := a.roles()
											return core.Style{
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												Width:          core.Pct(100),
												MinHeight:      core.Pt(48),
												Padding:        edgesXY(14, 10),
												Gap:            12,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: p.Hover},
												Active:         &core.Style{Background: p.Active},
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
														Color:      a.roles().Text,
													}
												},
											},
											core.Icon{
												SVG: lucide.ChevronDown(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
												},
											},
										},
									},
									providerItems...,
								),
								core.Dynamic(func(rowCx *core.Scope) core.Node {
									id := activeProvider.Get()
									kind := a.savedTranslationProviderPrefs(id).Kind
									if isConfigurableTranslationProvider(kind) {
										return core.Group{}
									}
									hairline := func() core.Node {
										return core.View{
											StyleFunc: func() core.Style {
												return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
											},
										}
									}
									if kind == providers.OfflineID {
										return core.Group{
											hairline(),
											s.translationOfflineTestRows(rowCx, offlineInventoryRev),
											hairline(),
											s.translationOfflineModelSourceRows(rowCx),
										}
									}
									return core.Group{
										hairline(),
										s.translationZeroConfigTestRow(rowCx, id),
									}
								}),
							},
						},
					),
					core.Dynamic(func(cfgCx *core.Scope) core.Node {
						id := activeProvider.Get()
						prefs := a.savedTranslationProviderPrefs(id)
						if prefs.Kind == providers.OfflineID {
							return s.translationOfflineModelsSection(cfgCx, offlineInventoryRev)
						}
						if !isConfigurableTranslationProvider(prefs.Kind) {
							return core.Group{}
						}
						return s.translationProviderConfig(cfgCx, prefs)
					}),
				},
			},
		},
	}
}

func (s *settingsState) translationCacheGroup(cx *core.Scope) core.Node {
	a := s.app
	if a.translationPrefs == nil {
		return core.Group{}
	}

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

	return a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationCacheGroup(cx) }, nil,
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
	)
}
