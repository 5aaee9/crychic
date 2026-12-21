// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/netproxy"
	"crychic/internal/translation"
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
	a.applyTranslationPrefs(a.effectiveTranslationPrefs())
}

func (a *App) applyTranslationPrefs(effective config.TranslationPrefs) {
	a.cancelTranslations()
	if a.translator != nil {
		a.translator.Close()
	}
	if !effective.CacheEnabled && a.translationPrefs.GetUntracked().CacheEnabled && a.translationCache != nil {
		a.translationCache.ClearTranslations()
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
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, nil, nil,
				core.View{
					Children: []core.Node{
						withTestID(
							a.lockableSwitch(cx, "translation.enabled", a.adwSwitchRowFunc(cx, func() string { return locales.TranslationEnable(cx) }, nil,
								func() bool { return a.translationPrefs.Get().Enabled },
								nil,
								func(on bool) { a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.Enabled = on }) },
							), func() string { return locales.TranslationEnable(cx) }),
							"translation-enable-row",
						),
						core.Show{
							When: func() bool { return a.translationPrefs.Get().Enabled },
							Then: func(optCx *core.Scope) core.Node {
								return core.Group{
									hairline(),
									a.adwSettingComboRow(optCx, "translation.display",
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
									a.adwSettingComboRow(optCx, "translation.target_language",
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
												StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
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
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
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
												MinHeight:      core.Pt(uiPt(48)),
												Padding:        edgesXY(uiPt(14), uiPt(10)),
												Gap:            uiPt(12),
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
														FontSize:   uiPt(14),
														FontWeight: core.FontWeightMedium,
														Color:      a.roles().Text,
													}
												},
											},
											adwRowTrailingIcon(core.Icon{
												SVG: lucide.ChevronDown(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
												},
											}),
										},
									},
									providerItems...,
								),
								core.Dynamic(func(rowCx *core.Scope) core.Node {
									id := activeProvider.Get()
									kind := a.savedTranslationProviderPrefs(id).Kind
									if kind == "" {
										kind = id
									}
									if !hasTranslationServiceInfo(kind) {
										return core.Group{}
									}
									return core.Group{
										core.View{
											StyleFunc: func() core.Style {
												return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
											},
										},
										s.translationServiceInfoRows(rowCx, kind),
									}
								}),
							},
						},
					),
					core.Dynamic(func(testCx *core.Scope) core.Node {
						return s.translationTestSection(testCx, activeProvider.Get(), offlineInventoryRev)
					}),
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

type onlineTranslationServiceInfo struct {
	DocsURL string
	EULAURL string
}

func onlineServiceInfo(kind string) (onlineTranslationServiceInfo, bool) {
	switch kind {
	case providers.GoogleWebID:
		return onlineTranslationServiceInfo{
			DocsURL: "https://support.google.com/translate",
			EULAURL: "https://policies.google.com/terms",
		}, true
	case providers.MicrosoftEdgeID:
		return onlineTranslationServiceInfo{
			DocsURL: "https://learn.microsoft.com/azure/ai-services/translator/",
			EULAURL: "https://www.microsoft.com/servicesagreement/",
		}, true
	case providers.GoogleCloudID:
		return onlineTranslationServiceInfo{
			DocsURL: "https://cloud.google.com/translate/docs",
			EULAURL: "https://cloud.google.com/terms",
		}, true
	case providers.AzureTranslatorID:
		return onlineTranslationServiceInfo{
			DocsURL: "https://learn.microsoft.com/azure/ai-services/translator/",
			EULAURL: "https://azure.microsoft.com/support/legal/",
		}, true
	case providers.DeepLID:
		return onlineTranslationServiceInfo{
			DocsURL: "https://developers.deepl.com/docs",
			EULAURL: "https://www.deepl.com/pro-license",
		}, true
	default:
		return onlineTranslationServiceInfo{}, false
	}
}

func hasTranslationServiceInfo(kind string) bool {
	if kind == providers.OfflineID {
		return true
	}
	info, ok := onlineServiceInfo(kind)
	return ok && (info.DocsURL != "" || info.EULAURL != "")
}

func (s *settingsState) translationServiceInfoRows(cx *core.Scope, kind string) core.Node {
	a := s.app
	if !hasTranslationServiceInfo(kind) {
		return core.Group{}
	}
	expanded := core.NewSignal(cx, false)

	var summary func() string
	if kind == providers.OfflineID {
		summary = func() string { return locales.TranslationOfflineModelSourceSummary(cx) }
	}

	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
			},
		}
	}

	return core.Group{
		withTestID(
			a.adwActionRowFunc(
				cx,
				func() string { return locales.TranslationServiceInfo(cx) },
				summary,
				adwRowTrailingIcon(core.Icon{
					SVGFunc: func() *core.SVG {
						if expanded.Get() {
							return lucide.ChevronUp()
						}
						return lucide.ChevronDown()
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
					},
				}),
				func() { expanded.Set(!expanded.GetUntracked()) },
			),
			"translation-service-info-toggle",
		),
		core.Show{
			When: expanded.Get,
			Then: func(detailCx *core.Scope) core.Node {
				if kind == providers.OfflineID {
					return s.translationOfflineServiceInfoDetails(detailCx)
				}
				info, ok := onlineServiceInfo(kind)
				if !ok {
					return core.Group{}
				}
				var rows core.Group
				if info.DocsURL != "" {
					docsURL := info.DocsURL
					rows = append(rows,
						hairline(),
						withTestID(
							a.adwActionRowFunc(
								detailCx,
								func() string { return locales.TranslationServiceDocumentation(detailCx) },
								func() string { return offlineSourceHost(docsURL) },
								a.adwExternalLinkIcon(),
								func() { detailCx.OpenURL(docsURL, nil) },
							),
							"translation-service-info-docs",
						),
					)
				}
				if info.EULAURL != "" {
					eulaURL := info.EULAURL
					rows = append(rows,
						hairline(),
						withTestID(
							a.adwActionRowFunc(
								detailCx,
								func() string { return locales.TranslationServiceEULA(detailCx) },
								func() string { return offlineSourceHost(eulaURL) },
								a.adwExternalLinkIcon(),
								func() { detailCx.OpenURL(eulaURL, nil) },
							),
							"translation-service-info-eula",
						),
					)
				}
				return rows
			},
		},
	}
}

func defaultOnlineTestTarget(preferred string) string {
	pref := strings.TrimSpace(preferred)
	if pref != "" {
		for _, opt := range translationLanguageOptions {
			if strings.EqualFold(opt.Code, pref) {
				return opt.Code
			}
		}
		if base, _, ok := strings.Cut(pref, "-"); ok {
			for _, opt := range translationLanguageOptions {
				if strings.EqualFold(opt.Code, base) {
					return opt.Code
				}
			}
		}
	}
	return "en"
}

func formatTranslationLatency(d time.Duration) string {
	if d < time.Millisecond {
		return "<1 ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2f s", d.Seconds())
}

func translationTestErrorMessage(cx *core.Scope, err error) string {
	if netproxy.IsProxyError(err) {
		return locales.ConnProblemProxy(cx)
	}
	var failure *translation.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case translation.ErrorCredentials:
			return locales.TranslationCredentials(cx)
		case translation.ErrorModelRequired:
			return locales.TranslationModel(cx)
		case translation.ErrorUnsupportedLanguage:
			return locales.TranslationLanguageUnsupported(cx)
		case translation.ErrorUnavailable:
			return locales.TranslationUnavailable(cx)
		}
	}
	return locales.TranslationFailed(cx)
}

func (s *settingsState) translationTestSection(cx *core.Scope, providerID string, inventoryRev *core.Signal[int]) core.Node {
	a := s.app
	isOffline := providerID == providers.OfflineID

	inputSig := core.NewSignal(cx, "")
	sourceSig := core.NewSignal(cx, "")
	targetSig := core.NewSignal(cx, "")
	translatingSig := core.NewSignal(cx, false)
	resultSig := core.NewSignal(cx, "")
	latencySig := core.NewSignal(cx, "")
	errMsgSig := core.NewSignal(cx, "")

	var cancel context.CancelFunc
	var version uint64
	alive := true

	cx.Cleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})

	installedTracked := func() []string {
		if inventoryRev != nil {
			_ = inventoryRev.Get()
		}
		return offlineInstalledLanguages(a.offlineCatalog)
	}
	installedUntracked := func() []string {
		return offlineInstalledLanguages(a.offlineCatalog)
	}

	effectiveOfflineTarget := func(installed []string, raw string) string {
		if raw != "" && slices.Contains(installed, raw) {
			return raw
		}
		return defaultOfflineTestTarget(a.translationTarget(cx), installed)
	}
	effectiveOfflineSource := func(installed []string, raw, target string) string {
		if raw != "" && slices.Contains(installed, raw) {
			return raw
		}
		return defaultOfflineTestSource(target, installed)
	}
	effectiveOnlineTarget := func(raw string) string {
		if raw != "" {
			return raw
		}
		return defaultOnlineTestTarget(string(a.translationTarget(cx)))
	}

	cancelActive := func() {
		version++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}

	clearOutput := func() {
		cancelActive()
		translatingSig.Set(false)
		resultSig.Set("")
		latencySig.Set("")
		errMsgSig.Set("")
	}

	runTranslate := func(text string) {
		cancelActive()
		mine := version

		if strings.TrimSpace(text) == "" {
			translatingSig.Set(false)
			resultSig.Set("")
			latencySig.Set("")
			errMsgSig.Set("")
			return
		}

		var src, tgt string
		if isOffline {
			installed := installedUntracked()
			tgt = effectiveOfflineTarget(installed, targetSig.GetUntracked())
			src = effectiveOfflineSource(installed, sourceSig.GetUntracked(), tgt)
		} else {
			tgt = effectiveOnlineTarget(targetSig.GetUntracked())
			src = sourceSig.GetUntracked()
		}

		var provider translation.Provider
		var err error
		timeout := 15 * time.Second
		if isOffline {
			provider = newOfflineTestProvider(a.offlineCatalog, a.offlineRuntime)
		} else {
			prefs := a.savedTranslationProviderPrefs(providerID)
			if prefs.Kind == "" {
				prefs.Kind = providerID
			}
			if isConfigurableTranslationProvider(prefs.Kind) {
				provider, err = providers.NewConfigured(prefs, a.translationSecrets, nil, nil)
				if err != nil {
					translatingSig.Set(false)
					resultSig.Set("")
					latencySig.Set("")
					var failure *translation.Error
					if errors.As(err, &failure) {
						errMsgSig.Set(translationTestErrorMessage(cx, err))
					} else {
						errMsgSig.Set(locales.TranslationServiceInvalid(cx))
					}
					return
				}
				if isLLMTranslationKind(prefs.Kind) {
					seconds := prefs.TimeoutSeconds
					if seconds == 0 {
						seconds = 120
					}
					timeout = time.Duration(seconds) * time.Second
				}
			} else {
				provider, err = newZeroConfigTranslationProvider(config.TranslationProviderPrefs{ID: providerID, Kind: providerID})
				if err != nil {
					translatingSig.Set(false)
					resultSig.Set("")
					latencySig.Set("")
					errMsgSig.Set(translationTestErrorMessage(cx, err))
					return
				}
			}
		}

		ctx, stop := context.WithTimeout(context.Background(), timeout)
		cancel = stop
		translatingSig.Set(true)
		errMsgSig.Set("")

		go func() {
			defer stop()
			started := time.Now()
			res, err := provider.Translate(ctx, translation.Request{
				Languages: translation.LanguagePair{
					Source: translation.Language(src),
					Target: translation.Language(tgt),
				},
				Format:   translation.TextPlain,
				Segments: []translation.Segment{{Text: text}},
			})
			elapsed := time.Since(started)
			canceled := ctx.Err() != nil
			cx.Post(func() {
				if !alive || mine != version {
					return
				}
				cancel = nil
				translatingSig.Set(false)
				if err != nil {
					if canceled {
						return
					}
					resultSig.Set("")
					latencySig.Set("")
					errMsgSig.Set(translationTestErrorMessage(cx, err))
					return
				}
				var out string
				if len(res.Segments) > 0 {
					out = res.Segments[0].Text
				}
				resultSig.Set(out)
				latencySig.Set(formatTranslationLatency(elapsed))
				errMsgSig.Set("")
			})
		}()
	}

	langChip := func(testID string, a11yLabel, valueLabel func() string, items ...core.Node) core.Node {
		return a.adwDropdownMenu(
			core.Style{FlexShrink: core.Shrink(1)},
			core.AlignStart,
			a11yLabel,
			testID,
			core.View{
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						MinHeight:      core.Pt(uiPt(32)),
						Padding:        edgesXY(uiPt(10), uiPt(5)),
						Gap:            uiPt(6),
						CornerRadius:   uiPt(8),
						Background:     p.Fill,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: p.Hover},
						Active:         &core.Style{Background: p.Active},
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: valueLabel,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(13),
								FontWeight: core.FontWeightMedium,
								Color:      a.roles().Text,
							}
						},
					},
					core.Icon{
						SVG: lucide.ChevronDown(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
						},
					},
				},
			},
			items...,
		)
	}

	panel := core.View{
		TestID: "translation-test-panel",
		Style: core.Style{
			Padding: edgesXY(uiPt(14), uiPt(12)),
			Gap:     uiPt(10),
		},
		Children: []core.Node{
			core.Dynamic(func(barCx *core.Scope) core.Node {
				if isOffline {
					installed := installedTracked()

					sourceItems := make([]core.Node, 0, len(installed))
					for _, code := range installed {
						c := code
						sourceItems = append(sourceItems, a.adwContextMenuRadioItemFunc(
							nil,
							func() string { return offlineLanguageLabel(c) },
							func() bool {
								tgt := effectiveOfflineTarget(installed, targetSig.Get())
								return effectiveOfflineSource(installed, sourceSig.Get(), tgt) == c
							},
							func() { sourceSig.Set(c) },
						))
					}

					targetItems := make([]core.Node, 0, len(installed))
					for _, code := range installed {
						c := code
						targetItems = append(targetItems, a.adwContextMenuRadioItemFunc(
							nil,
							func() string { return offlineLanguageLabel(c) },
							func() bool { return effectiveOfflineTarget(installed, targetSig.Get()) == c },
							func() { targetSig.Set(c) },
						))
					}

					swapDisabled := func() bool {
						tgt := effectiveOfflineTarget(installed, targetSig.Get())
						src := effectiveOfflineSource(installed, sourceSig.Get(), tgt)
						return src == tgt
					}
					swapBtn := a.adwIconButtonFunc(
						barCx,
						lucide.ArrowLeftRight,
						func() string { return locales.TranslationOfflineSwapLanguages(barCx) },
						nil,
						func() {
							tgt := effectiveOfflineTarget(installed, targetSig.GetUntracked())
							src := effectiveOfflineSource(installed, sourceSig.GetUntracked(), tgt)
							if src == tgt {
								return
							}
							sourceSig.Set(tgt)
							targetSig.Set(src)
						},
					)
					swapBtn.Disabled = swapDisabled

					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							Wrap:       core.Wrap,
							AlignItems: core.AlignCenter,
							ColumnGap:  uiPt(6),
							RowGap:     uiPt(6),
						},
						Children: []core.Node{
							langChip(
								"translation-test-source",
								func() string { return locales.TranslationSource(barCx) },
								func() string {
									tgt := effectiveOfflineTarget(installed, targetSig.Get())
									return offlineLanguageLabel(effectiveOfflineSource(installed, sourceSig.Get(), tgt))
								},
								sourceItems...,
							),
							withTestID(swapBtn, "translation-test-swap"),
							langChip(
								"translation-test-target",
								func() string { return locales.TranslationTarget(barCx) },
								func() string {
									return offlineLanguageLabel(effectiveOfflineTarget(installed, targetSig.Get()))
								},
								targetItems...,
							),
						},
					}
				}

				sourceItems := a.translationLanguageMenuItems(
					sourceSig.Get,
					func() string { return locales.TranslationAutoDetect(barCx) },
					func(code string) { sourceSig.Set(code) },
				)

				targetList := make([]core.Node, 0, len(translationLanguageOptions))
				for _, opt := range translationLanguageOptions {
					code := opt.Code
					label := opt.Label
					targetList = append(targetList, a.adwContextMenuRadioItemFunc(
						nil,
						func() string { return label },
						func() bool { return effectiveOnlineTarget(targetSig.Get()) == code },
						func() { targetSig.Set(code) },
					))
				}
				targetItems := []core.Node{
					core.Scroll{
						Style:    core.Style{MaxHeight: core.Pt(uiPt(240))},
						Children: targetList,
					},
				}

				swapDisabled := func() bool {
					src := sourceSig.Get()
					tgt := effectiveOnlineTarget(targetSig.Get())
					return src == "" || src == tgt
				}
				swapBtn := a.adwIconButtonFunc(
					barCx,
					lucide.ArrowLeftRight,
					func() string { return locales.TranslationOfflineSwapLanguages(barCx) },
					nil,
					func() {
						src := sourceSig.GetUntracked()
						tgt := effectiveOnlineTarget(targetSig.GetUntracked())
						if src == "" || src == tgt {
							return
						}
						sourceSig.Set(tgt)
						targetSig.Set(src)
					},
				)
				swapBtn.Disabled = swapDisabled

				return core.View{
					Style: core.Style{
						Direction:  core.Row,
						Wrap:       core.Wrap,
						AlignItems: core.AlignCenter,
						ColumnGap:  uiPt(6),
						RowGap:     uiPt(6),
					},
					Children: []core.Node{
						langChip(
							"translation-test-source",
							func() string { return locales.TranslationSource(barCx) },
							func() string {
								if src := sourceSig.Get(); src != "" {
									return translationLanguageLabel(src)
								}
								return locales.TranslationAutoDetect(barCx)
							},
							sourceItems...,
						),
						withTestID(swapBtn, "translation-test-swap"),
						langChip(
							"translation-test-target",
							func() string { return locales.TranslationTarget(barCx) },
							func() string {
								return translationLanguageLabel(effectiveOnlineTarget(targetSig.Get()))
							},
							targetItems...,
						),
					},
				}
			}),
			core.View{
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Background:   p.Fill,
						CornerRadius: uiPt(8),
						BorderWidth:  1,
						BorderColor:  p.Border,
						Padding:      core.Edges{Left: uiPt(10), Right: uiPt(6), Top: uiPt(4), Bottom: uiPt(4)},
						Gap:          uiPt(4),
					}
				},
				Children: []core.Node{
					func() core.Node {
						inputRef := new(core.Ref)
						return a.adwTextInputMenu(cx, textInputMenuOptions{
							Ref: inputRef,
							Style: core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
							},
						}, core.Input{
							Ref:             inputRef,
							TestID:          "translation-test-input",
							Value:           inputSig.Get,
							PlaceholderFunc: func() string { return locales.TranslationOfflineTestPlaceholder(cx) },
							OnChange: func(v string) {
								inputSig.Set(v)
								if strings.TrimSpace(v) == "" {
									clearOutput()
								}
							},
							OnSubmit: func(v string) {
								runTranslate(v)
							},
							StyleFunc: func() core.Style {
								return core.Style{
									MinWidth: core.Pt(0),
									Height:   core.Pt(uiPt(26)),
									FontSize: uiPt(13.5),
									Color:    a.roles().Text,
								}
							},
						})
					}(),
					core.Show{
						When: func() bool { return inputSig.Get() != "" && !translatingSig.Get() },
						Then: func(btnCx *core.Scope) core.Node {
							return core.View{
								TestID:    "translation-test-clear",
								LabelFunc: func() string { return locales.TranslationOfflineClearInput(btnCx) },
								Tooltip:   a.tooltipFunc(func() string { return locales.TranslationOfflineClearInput(btnCx) }),
								OnPress: func(core.PressEvent) {
									inputSig.Set("")
									clearOutput()
								},
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Width:          core.Pt(uiPt(26)),
										Height:         core.Pt(uiPt(26)),
										CornerRadius:   uiPt(6),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.Hover},
										Active:         &core.Style{Background: p.Active},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.X(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
										},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{
							Width:          core.Pt(uiPt(28)),
							Height:         core.Pt(uiPt(28)),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.NoShrink,
						},
						Children: []core.Node{
							core.Show{
								When: translatingSig.Get,
								Then: func(*core.Scope) core.Node {
									return nsui.Spinner{
										Size:      uiPt(14),
										LineWidth: uiPt(2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(btnCx *core.Scope) core.Node {
									disabled := func() bool { return strings.TrimSpace(inputSig.Get()) == "" }
									return core.View{
										TestID:    "translation-test-run",
										LabelFunc: func() string { return locales.TranslationTranslate(btnCx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.TranslationTranslate(btnCx) }),
										Disabled:  disabled,
										OnPress: func(core.PressEvent) {
											if disabled() {
												return
											}
											runTranslate(inputSig.GetUntracked())
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											return core.Style{
												Width:          core.Pt(uiPt(28)),
												Height:         core.Pt(uiPt(28)),
												CornerRadius:   uiPt(6),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: p.Hover},
												Active:         &core.Style{Background: p.Active},
												Disabled:       &core.Style{Opacity: core.Alpha(0.45)},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Languages(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
												},
											},
										},
									}
								},
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return resultSig.Get() != "" || errMsgSig.Get() != "" },
				Then: func(outCx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Background:   a.roles().Fill,
								CornerRadius: uiPt(8),
								Padding:      core.Edges{Left: uiPt(12), Right: uiPt(8), Top: uiPt(8), Bottom: uiPt(8)},
								Gap:          uiPt(8),
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: uiPt(2)},
								Children: []core.Node{
									core.Show{
										When: func() bool { return errMsgSig.Get() != "" },
										Then: func(*core.Scope) core.Node {
											return core.Text{
												TestID:      "translation-test-error",
												ContentFunc: errMsgSig.Get,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Text{
												TestID:      "translation-test-output",
												ContentFunc: resultSig.Get,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(14), Color: a.roles().Text}
												},
											}
										},
									},
								},
							},
							core.Show{
								When: func() bool { return errMsgSig.Get() == "" && resultSig.Get() != "" },
								Then: func(copyCx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
											FlexShrink: core.NoShrink,
										},
										Children: []core.Node{
											core.Show{
												When: func() bool { return latencySig.Get() != "" },
												Then: func(*core.Scope) core.Node {
													return core.Text{
														TestID:      "translation-test-latency",
														ContentFunc: latencySig.Get,
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary}
														},
													}
												},
											},
											withTestID(
												a.adwIconButtonFunc(
													copyCx,
													lucide.Copy,
													func() string { return locales.TranslationOfflineCopyResult(copyCx) },
													nil,
													func() {
														copyCx.SetClipboard(resultSig.GetUntracked())
														a.showToast(locales.TranslationOfflineCopiedResult(copyCx))
													},
												),
												"translation-test-copy",
											),
										},
									}
								},
							},
						},
					}
				},
			},
		},
	}

	return a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationTestTranslation(cx) }, nil, panel)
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
		a.lockableSwitch(cx, "translation.cache", a.adwSwitchRowFunc(cx, func() string { return locales.TranslationCache(cx) }, nil,
			func() bool { return a.translationPrefs.Get().CacheEnabled },
			nil,
			func(on bool) {
				a.saveTranslationPrefs(func(prefs *config.TranslationPrefs) { prefs.CacheEnabled = on })
			},
		), func() string { return locales.TranslationCache(cx) }),
		a.adwSettingComboRow(cx, "translation.cache_retention_seconds",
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
