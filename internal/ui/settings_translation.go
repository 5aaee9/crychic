// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/netproxy"
	"crychic/internal/translation"
	"crychic/internal/translation/providers"

	"crychic/internal/theme"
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
	a.savePrefs(func(prefs *config.Preferences) { change(&prefs.Translation) })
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
	a.savePrefs(func(prefs *config.Preferences) {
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
			Style: core.Style{Height: core.Pt(1), Background: theme.ColorHairline},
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
												SVG:   lucide.ChevronRight(),
												Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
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

	// Saving a draft updates the preferences, but only switching providers
	// should dispose the editor and cancel its test request.
	providerSlot := func(build func(*core.Scope, config.TranslationProviderPrefs) core.Node) core.Node {
		return core.Each(
			func() []string { return []string{activeProvider.Get()} },
			func(id string) string { return id },
			func(cx *core.Scope, id func() string, _ func() int) core.Node {
				return build(cx, a.savedTranslationProviderPrefs(id()))
			},
		)
	}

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
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Width:          core.Pct(100),
											MinHeight:      core.Pt(uiPt(48)),
											Padding:        edgesXY(uiPt(14), uiPt(10)),
											Gap:            uiPt(12),
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: theme.ColorHover},
											Active:         &core.Style{Background: theme.ColorActive},
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return a.translationProviderName(cx, activeProvider.Get()) },
												MaxLines:    1,
												Style: core.Style{
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													FontSize:   uiPt(14),
													FontWeight: core.FontWeightMedium,
													Color:      theme.ColorText,
												},
											},
											adwRowTrailingIcon(core.Icon{
												SVG:   lucide.ChevronDown(),
												Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
											}),
										},
									},
									providerItems...,
								),
								providerSlot(func(cx *core.Scope, prefs config.TranslationProviderPrefs) core.Node {
									kind := prefs.Kind
									if kind == "" {
										kind = prefs.ID
									}
									return s.translationServiceInfoRows(cx, kind)
								}),
							},
						},
					),
					providerSlot(func(cx *core.Scope, prefs config.TranslationProviderPrefs) core.Node {
						inventoryRev := core.NewSignal(cx, 0)
						test := s.translationTestSection(cx, prefs.ID, inventoryRev)
						if prefs.Kind == providers.OfflineID {
							return core.Group{test, s.translationOfflineModelsSection(cx, inventoryRev)}
						}
						if isConfigurableTranslationProvider(prefs.Kind) {
							return core.Group{test, s.translationProviderConfig(cx, prefs)}
						}
						return test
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
			Style: core.Style{Height: core.Pt(1), Background: theme.ColorHairline},
		}
	}

	return core.Group{
		hairline(),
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
					Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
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
			if failure.Language != "" {
				return locales.TranslationModelLanguage(cx, offlineLanguageLabel(string(failure.Language)))
			}
			return locales.TranslationModel(cx)
		case translation.ErrorUnsupportedLanguage:
			return locales.TranslationLanguageUnsupported(cx)
		case translation.ErrorUnavailable:
			return locales.TranslationUnavailable(cx)
		}
	}
	return locales.TranslationFailed(cx)
}

func formattingExampleLabel(cx *core.Scope, id string) string {
	switch id {
	case "styles":
		return locales.TranslationFormatExampleStyles(cx)
	case "link_code":
		return locales.TranslationFormatExampleLinkCode(cx)
	case "word_order":
		return locales.TranslationFormatExampleWordOrder(cx)
	case "strikethrough":
		return locales.TranslationFormatExampleStrike(cx)
	default:
		return id
	}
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

	fmtExpandedSig := core.NewSignal(cx, false)
	fmtRunningSig := core.NewSignal(cx, false)
	fmtReportSig := core.NewSignalFunc(cx, providers.FormattingCheckReport{}, nil)
	fmtErrSig := core.NewSignal(cx, "")

	var cancel context.CancelFunc
	var version uint64
	var fmtCancel context.CancelFunc
	var fmtVersion uint64
	alive := true

	cx.Cleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if fmtCancel != nil {
			fmtCancel()
			fmtCancel = nil
		}
	})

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

	buildTestProvider := func() (translation.Provider, time.Duration, string) {
		timeout := 15 * time.Second
		if isOffline {
			return newOfflineTestProvider(a.offlineCatalog, a.offlineRuntime), timeout, ""
		}
		prefs := a.savedTranslationProviderPrefs(providerID)
		if prefs.Kind == "" {
			prefs.Kind = providerID
		}
		if isConfigurableTranslationProvider(prefs.Kind) {
			provider, err := providers.NewConfigured(prefs, a.translationSecrets, nil, nil)
			if err != nil {
				var failure *translation.Error
				if errors.As(err, &failure) {
					return nil, 0, translationTestErrorMessage(cx, err)
				}
				return nil, 0, locales.TranslationServiceInvalid(cx)
			}
			if isLLMTranslationKind(prefs.Kind) {
				seconds := prefs.TimeoutSeconds
				if seconds == 0 {
					seconds = 120
				}
				timeout = time.Duration(seconds) * time.Second
			}
			return provider, timeout, ""
		}
		provider, err := newZeroConfigTranslationProvider(config.TranslationProviderPrefs{ID: providerID, Kind: providerID})
		if err != nil {
			return nil, 0, translationTestErrorMessage(cx, err)
		}
		return provider, timeout, ""
	}

	cancelActive := func() {
		version++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}

	cancelFormatCheck := func() {
		fmtVersion++
		if fmtCancel != nil {
			fmtCancel()
			fmtCancel = nil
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
			installed := offlineInstalledLanguages(a.offlineCatalog)
			tgt = effectiveOfflineTarget(installed, targetSig.GetUntracked())
			src = effectiveOfflineSource(installed, sourceSig.GetUntracked(), tgt)
		} else {
			tgt = effectiveOnlineTarget(targetSig.GetUntracked())
			src = sourceSig.GetUntracked()
		}

		provider, timeout, errMsg := buildTestProvider()
		if errMsg != "" {
			translatingSig.Set(false)
			resultSig.Set("")
			latencySig.Set("")
			errMsgSig.Set(errMsg)
			return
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

	resolveFormattingPair := func() translation.LanguagePair {
		if isOffline {
			installed := offlineInstalledLanguages(a.offlineCatalog)
			tgt := effectiveOfflineTarget(installed, targetSig.GetUntracked())
			src := effectiveOfflineSource(installed, sourceSig.GetUntracked(), tgt)
			if tgt == "en" && !slices.Contains(installed, "zh") && !slices.Contains(installed, "zh-Hans") && src != "" && src != "en" {
				return translation.LanguagePair{Source: "en", Target: translation.Language(src)}
			}
			if tgt != "en" && src != "zh" && src != "zh-Hans" {
				return translation.LanguagePair{Source: "en", Target: translation.Language(tgt)}
			}
			return translation.LanguagePair{Source: translation.Language(src), Target: translation.Language(tgt)}
		}
		return translation.LanguagePair{
			Source: translation.Language(sourceSig.GetUntracked()),
			Target: translation.Language(effectiveOnlineTarget(targetSig.GetUntracked())),
		}
	}

	runFormattingCheck := func() {
		cancelFormatCheck()
		mine := fmtVersion
		fmtExpandedSig.Set(true)

		provider, timeout, errMsg := buildTestProvider()
		if errMsg != "" {
			fmtRunningSig.Set(false)
			fmtReportSig.Set(providers.FormattingCheckReport{})
			fmtErrSig.Set(errMsg)
			return
		}

		pair := resolveFormattingPair()
		ctx, stop := context.WithTimeout(context.Background(), timeout)
		fmtCancel = stop
		fmtRunningSig.Set(true)
		fmtErrSig.Set("")

		go func() {
			defer stop()
			report, err := providers.CheckFormatting(ctx, provider, pair)
			canceled := ctx.Err() != nil
			cx.Post(func() {
				if !alive || mine != fmtVersion {
					return
				}
				fmtCancel = nil
				fmtRunningSig.Set(false)
				if err != nil {
					if canceled {
						return
					}
					fmtReportSig.Set(providers.FormattingCheckReport{})
					fmtErrSig.Set(translationTestErrorMessage(cx, err))
					return
				}
				fmtReportSig.Set(report)
				fmtErrSig.Set("")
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
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					MinHeight:      core.Pt(uiPt(32)),
					Padding:        edgesXY(uiPt(10), uiPt(5)),
					Gap:            uiPt(6),
					CornerRadius:   uiPt(8),
					Background:     theme.ColorFill,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: theme.ColorHover},
					Active:         &core.Style{Background: theme.ColorActive},
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: valueLabel,
						MaxLines:    1,
						Style: core.Style{
							FontSize:   uiPt(13),
							FontWeight: core.FontWeightMedium,
							Color:      theme.ColorText,
						},
					},
					core.Icon{
						SVG:   lucide.ChevronDown(),
						Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary, FlexShrink: core.NoShrink},
					},
				},
			},
			items...,
		)
	}

	source := sourceSig.Get
	target := func() string { return effectiveOnlineTarget(targetSig.Get()) }
	label := translationLanguageLabel
	var sourceItems, targetItems []core.Node
	if isOffline {
		installed := core.NewMemoFunc(cx, func() []string {
			if inventoryRev != nil {
				_ = inventoryRev.Get()
			}
			return offlineInstalledLanguages(a.offlineCatalog)
		}, slices.Equal)
		target = func() string { return effectiveOfflineTarget(installed.Get(), targetSig.Get()) }
		source = func() string { return effectiveOfflineSource(installed.Get(), sourceSig.Get(), target()) }
		label = offlineLanguageLabel
		items := func(selected func() string, selectCode func(string)) []core.Node {
			return []core.Node{core.Each(installed.Get, func(code string) string { return code },
				func(_ *core.Scope, code func() string, _ func() int) core.Node {
					return a.adwContextMenuRadioItemFunc(nil,
						func() string { return offlineLanguageLabel(code()) },
						func() bool { return selected() == code() },
						func() { selectCode(code()) },
					)
				},
			)}
		}
		sourceItems = items(source, sourceSig.Set)
		targetItems = items(target, targetSig.Set)
	} else {
		sourceItems = a.translationLanguageMenuItems(source, func() string { return locales.TranslationAutoDetect(cx) }, sourceSig.Set)
		list := make([]core.Node, 0, len(translationLanguageOptions))
		for _, opt := range translationLanguageOptions {
			list = append(list, a.adwContextMenuRadioItemFunc(nil,
				func() string { return opt.Label },
				func() bool { return target() == opt.Code },
				func() { targetSig.Set(opt.Code) },
			))
		}
		targetItems = []core.Node{core.Scroll{
			Style:    core.Style{MaxHeight: core.Pt(uiPt(240))},
			Children: list,
		}}
	}

	swapBtn := a.adwIconButtonFunc(cx, lucide.ArrowLeftRight,
		func() string { return locales.TranslationOfflineSwapLanguages(cx) }, nil,
		func() {
			src, tgt := source(), target()
			if src == "" || src == tgt {
				return
			}
			sourceSig.Set(tgt)
			targetSig.Set(src)
		},
	)
	swapBtn.Disabled = func() bool {
		src := source()
		return src == "" || src == target()
	}

	panel := core.View{
		TestID: "translation-test-panel",
		Style: core.Style{
			Padding: edgesXY(uiPt(14), uiPt(12)),
			Gap:     uiPt(10),
		},
		Children: []core.Node{
			core.View{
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
						func() string { return locales.TranslationSource(cx) },
						func() string {
							if src := source(); src != "" {
								return label(src)
							}
							return locales.TranslationAutoDetect(cx)
						},
						sourceItems...,
					),
					withTestID(swapBtn, "translation-test-swap"),
					langChip(
						"translation-test-target",
						func() string { return locales.TranslationTarget(cx) },
						func() string { return label(target()) },
						targetItems...,
					),
				},
			},
			core.View{
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Background:   theme.ColorFill,
					CornerRadius: uiPt(8),
					BorderWidth:  1,
					BorderColor:  theme.ColorBorder,
					Padding:      core.Edges{Left: uiPt(10), Right: uiPt(6), Top: uiPt(4), Bottom: uiPt(4)},
					Gap:          uiPt(4),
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
							Style: core.Style{
								MinWidth: core.Pt(0),
								Height:   core.Pt(uiPt(26)),
								FontSize: uiPt(13.5),
								Color:    theme.ColorText,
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
								Style: core.Style{
									Width:          core.Pt(uiPt(26)),
									Height:         core.Pt(uiPt(26)),
									CornerRadius:   uiPt(6),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: theme.ColorHover},
									Active:         &core.Style{Background: theme.ColorActive},
								},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.X(),
										Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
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
										Style: core.Style{
											Width:          core.Pt(uiPt(28)),
											Height:         core.Pt(uiPt(28)),
											CornerRadius:   uiPt(6),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: theme.ColorHover},
											Active:         &core.Style{Background: theme.ColorActive},
											Disabled:       &core.Style{Opacity: core.Alpha(0.45)},
										},
										Children: []core.Node{
											core.Icon{
												SVG:   lucide.Languages(),
												Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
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
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Background:   theme.ColorFill,
							CornerRadius: uiPt(8),
							Padding:      core.Edges{Left: uiPt(12), Right: uiPt(8), Top: uiPt(8), Bottom: uiPt(8)},
							Gap:          uiPt(8),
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
												Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Text{
												TestID:      "translation-test-output",
												ContentFunc: resultSig.Get,
												Selectable:  core.SelectableOn,
												Style:       core.Style{FontSize: uiPt(14), Color: theme.ColorText},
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
														Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextSecondary},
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

	formatCheckSection := core.View{
		TestID: "translation-format-check-section",
		Children: []core.Node{
			core.View{Style: core.Style{Height: core.Pt(1), Background: theme.ColorHairline}},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					MinHeight:      core.Pt(uiPt(52)),
					Padding:        core.Edges{Left: uiPt(14), Right: uiPt(14), Top: uiPt(8), Bottom: uiPt(8)},
					Gap:            uiPt(10),
					Hover:          &core.Style{Background: theme.ColorHover},
					Active:         &core.Style{Background: theme.ColorActive},
				},
				Children: []core.Node{
					core.View{
						TestID: "translation-format-check-toggle",
						OnPress: func(core.PressEvent) {
							fmtExpandedSig.Set(!fmtExpandedSig.GetUntracked())
						},
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Gap:        uiPt(2),
							Cursor:     core.CursorPointer,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.TranslationFormatCheck(cx) },
								MaxLines:    1,
								Style:       core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightMedium, Color: theme.ColorText},
							},
							core.Text{
								TestID: "translation-format-check-summary",
								ContentFunc: func() string {
									if fmtRunningSig.Get() {
										return locales.TranslationFormatCheckRunning(cx)
									}
									if msg := fmtErrSig.Get(); msg != "" {
										return msg
									}
									rep := fmtReportSig.Get()
									if len(rep.Items) > 0 {
										if !rep.SupportsTaggedHTML {
											return locales.TranslationFormatCheckSegmented(cx)
										}
										if rep.PassedCount == len(rep.Items) {
											return locales.TranslationFormatCheckPreserved(cx)
										}
										return locales.TranslationFormatCheckSummary(cx, strconv.Itoa(rep.PassedCount), strconv.Itoa(len(rep.Items)))
									}
									return locales.TranslationFormatCheckHint(cx)
								},
								StyleFunc: func() core.Style {
									p := a.roles()
									c := p.TextMuted
									if fmtErrSig.Get() != "" {
										c = p.Danger
									} else if rep := fmtReportSig.Get(); len(rep.Items) > 0 && !fmtRunningSig.Get() && rep.SupportsTaggedHTML && rep.PassedCount < len(rep.Items) {
										c = p.Warning
									}
									return core.Style{FontSize: uiPt(12), LineHeight: uiPt(14), Color: c}
								},
							},
						},
					},
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(8),
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									return !fmtRunningSig.Get() && fmtErrSig.Get() == "" && len(fmtReportSig.Get().Items) > 0
								},
								Then: func(*core.Scope) core.Node {
									return core.Text{
										TestID: "translation-format-check-latency",
										ContentFunc: func() string {
											return formatTranslationLatency(fmtReportSig.Get().Duration)
										},
										Style: core.Style{FontSize: uiPt(12), Color: theme.ColorTextSecondary},
									}
								},
							},
							core.View{
								Style: core.Style{
									MinWidth:       core.Pt(uiPt(52)),
									Height:         core.Pt(uiPt(34)),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.Show{
										When: fmtRunningSig.Get,
										Then: func(*core.Scope) core.Node {
											return nsui.Spinner{
												Size:      uiPt(15),
												LineWidth: uiPt(2),
												Tint:      func() core.Color { return a.roles().Accent },
											}
										},
										Else: func(btnCx *core.Scope) core.Node {
											return withTestID(
												a.adwCompactButton(btnCx, func() string { return locales.TranslationFormatCheckRun(btnCx) }, adwButtonRegular, runFormattingCheck),
												"translation-format-check-run",
											)
										},
									},
								},
							},
							core.View{
								OnPress: func(core.PressEvent) {
									fmtExpandedSig.Set(!fmtExpandedSig.GetUntracked())
								},
								Style: core.Style{Cursor: core.CursorPointer},
								Children: []core.Node{
									adwRowTrailingIcon(core.Icon{
										SVGFunc: func() *core.SVG {
											if fmtExpandedSig.Get() {
												return lucide.ChevronUp()
											}
											return lucide.ChevronDown()
										},
										Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
									}),
								},
							},
						},
					},
				},
			},
			core.Show{
				When: fmtExpandedSig.Get,
				Then: func(listCx *core.Scope) core.Node {
					_, previewExamples := providers.FormattingExamples(translation.Language(sourceSig.GetUntracked()), translation.Language(target()))
					rows := make([]core.Node, 0, len(previewExamples)*2)
					for i := range previewExamples {
						idx := i
						rows = append(rows,
							core.View{Style: core.Style{Height: core.Pt(1), Background: theme.ColorHairline}},
							core.View{
								TestID: fmt.Sprintf("translation-format-check-item-%d", idx),
								Style: core.Style{
									Padding: edgesXY(uiPt(14), uiPt(10)),
									Gap:     uiPt(4),
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Gap:            uiPt(8),
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													rep := fmtReportSig.Get()
													if idx < len(rep.Items) {
														return formattingExampleLabel(listCx, rep.Items[idx].ID)
													}
													_, exs := providers.FormattingExamples(translation.Language(source()), translation.Language(target()))
													if idx < len(exs) {
														return formattingExampleLabel(listCx, exs[idx].ID)
													}
													return ""
												},
												MaxLines: 1,
												Style:    core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightMedium, Color: theme.ColorTextSecondary},
											},
											core.Show{
												When: fmtRunningSig.Get,
												Then: func(*core.Scope) core.Node {
													return nsui.Spinner{
														Size:      uiPt(12),
														LineWidth: uiPt(1.75),
														Tint:      func() core.Color { return a.roles().TextSecondary },
													}
												},
												Else: func(statusCx *core.Scope) core.Node {
													return core.Show{
														When: func() bool {
															rep := fmtReportSig.Get()
															return idx < len(rep.Items)
														},
														Then: func(badgeCx *core.Scope) core.Node {
															return core.Show{
																When: func() bool {
																	rep := fmtReportSig.Get()
																	return idx < len(rep.Items) && !rep.Items[idx].Passed
																},
																Then: func(failCx *core.Scope) core.Node {
																	return core.Text{
																		TestID:      fmt.Sprintf("translation-format-check-failed-%d", idx),
																		ContentFunc: func() string { return locales.TranslationFormatCheckAltered(failCx) },
																		Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorDanger, FlexShrink: core.NoShrink},
																	}
																},
																Else: func(okCx *core.Scope) core.Node {
																	return core.Text{
																		TestID:      fmt.Sprintf("translation-format-check-preserved-%d", idx),
																		ContentFunc: func() string { return locales.TranslationFormatCheckPreserved(okCx) },
																		Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
																	}
																},
															}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool {
											if fmtRunningSig.Get() {
												return false
											}
											rep := fmtReportSig.Get()
											return idx < len(rep.Items) && !rep.Items[idx].Passed && rep.Items[idx].RawReply != ""
										},
										Then: func(*core.Scope) core.Node {
											return core.Text{
												TestID: fmt.Sprintf("translation-format-check-raw-%d", idx),
												ContentFunc: func() string {
													rep := fmtReportSig.Get()
													if idx < len(rep.Items) {
														return rep.Items[idx].RawReply
													}
													return ""
												},
												Selectable: core.SelectableOn,
												Style:      core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
											}
										},
										Else: func(richCx *core.Scope) core.Node {
											return a.richTextView(richCx, richTextViewOptions{
												TestID:    fmt.Sprintf("translation-format-check-preview-%d", idx),
												TextScale: func() float32 { return 0.94 },
												DocumentFunc: func() textview.Document {
													p := a.roles()
													rep := fmtReportSig.Get()
													if idx < len(rep.Items) && rep.Items[idx].Passed {
														return richPreviewDocument(rep.Items[idx].TranslatedHTML, "", p.Card, p.Text)
													}
													_, exs := providers.FormattingExamples(translation.Language(source()), translation.Language(target()))
													if idx < len(exs) {
														return richPreviewDocument(exs[idx].SourceHTML, "", p.Card, p.TextMuted)
													}
													return textview.Document{}
												},
											})
										},
									},
								},
							},
						)
					}
					return core.View{
						TestID:   "translation-format-check-list",
						Children: rows,
					}
				},
			},
		},
	}

	return a.adwPreferencesGroupFunc(cx, func() string { return locales.TranslationTestTranslation(cx) }, nil, core.View{
		Children: []core.Node{panel, formatCheckSection},
	})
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
