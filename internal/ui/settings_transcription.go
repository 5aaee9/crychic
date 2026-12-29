// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/transcription"
)

const (
	tinyasrProjectURL = "https://huggingface.co/TelegramMessenger/TinyASR"
	tinyasrLicenseURL = "https://www.gnu.org/licenses/gpl-3.0.html"
	tinyasrLicenseID  = "GPL-3.0-or-later (Silero VAD: MIT)"
)

var transcriptionCommonPacks = []string{
	"zh",
	"yue",
	"en-es-it-pt",
	"ja",
	"ko",
	"fr-de",
	"en-ru-uk",
	"ar",
	"hi-mr-ur",
	"vi",
	"th-lo",
	"id-ms",
	"tr-az",
	"pl-cs-sk",
	"nl-sv-no-da-is-af",
}

var transcriptionExtraLanguageNames = map[string]offlineLanguageMeta{
	"yue":     {autonym: "粵語", english: "Cantonese"},
	"as":      {autonym: "অসমীয়া", english: "Assamese"},
	"or":      {autonym: "ଓଡ଼ିଆ", english: "Odia"},
	"tk":      {autonym: "Türkmençe", english: "Turkmen"},
	"en":      {autonym: "English", english: "English"},
	"no":      {autonym: "Norsk", english: "Norwegian"},
	"hy":      {autonym: "Հայերեն", english: "Armenian"},
	"ka":      {autonym: "ქართული", english: "Georgian"},
	"kk":      {autonym: "Қазақша", english: "Kazakh"},
	"ky":      {autonym: "Кыргызча", english: "Kyrgyz"},
	"mn":      {autonym: "Монгол", english: "Mongolian"},
	"my":      {autonym: "မြန်မာ", english: "Burmese"},
	"ne":      {autonym: "नेपाली", english: "Nepali"},
	"pa":      {autonym: "ਪੰਜਾਬੀ", english: "Punjabi"},
	"si":      {autonym: "සිංහල", english: "Sinhala"},
	"sw":      {autonym: "Kiswahili", english: "Swahili"},
	"tg":      {autonym: "Тоҷикӣ", english: "Tajik"},
	"uz":      {autonym: "Oʻzbekcha", english: "Uzbek"},
	"am":      {autonym: "አማርኛ", english: "Amharic"},
	"km":      {autonym: "ខ្មែរ", english: "Khmer"},
	"lo":      {autonym: "ລາວ", english: "Lao"},
	"ku":      {autonym: "Kurdî", english: "Kurdish"},
	"ps":      {autonym: "پښتو", english: "Pashto"},
	"sd":      {autonym: "سنڌي", english: "Sindhi"},
	"cy":      {autonym: "Cymraeg", english: "Welsh"},
	"ga":      {autonym: "Gaeilge", english: "Irish"},
	"mt":      {autonym: "Malti", english: "Maltese"},
	"lb":      {autonym: "Lëtzebuergesch", english: "Luxembourgish"},
	"mk":      {autonym: "Македонски", english: "Macedonian"},
	"tt":      {autonym: "Татарча", english: "Tatar"},
	"ba":      {autonym: "Башҡортса", english: "Bashkir"},
	"tg-Cyrl": {autonym: "Тоҷикӣ", english: "Tajik"},
}

func transcriptionLanguageLabel(code string) string {
	if code == "" {
		return ""
	}
	if meta, ok := transcriptionExtraLanguageNames[code]; ok && meta.autonym != "" {
		return meta.autonym
	}
	if lbl := offlineLanguageLabel(code); lbl != code {
		return lbl
	}
	base := strings.ToLower(strings.Split(code, "-")[0])
	if base != code {
		if meta, ok := transcriptionExtraLanguageNames[base]; ok && meta.autonym != "" {
			return meta.autonym
		}
		if lbl := offlineLanguageLabel(base); lbl != base {
			return lbl
		}
	}
	return code
}

func transcriptionPackLabel(cat *transcription.Catalog, packID string) string {
	if cat == nil {
		return packID
	}
	spec, ok := cat.Pack(packID)
	if !ok {
		return packID
	}
	return transcriptionPackTitle(spec)
}

func transcriptionPackTitle(spec transcription.PackSpec) string {
	seen := make(map[string]struct{}, len(spec.Languages))
	labels := make([]string, 0, len(spec.Languages))
	for _, code := range spec.Languages {
		lbl := transcriptionLanguageLabel(code)
		if _, dup := seen[lbl]; dup || lbl == "" {
			continue
		}
		seen[lbl] = struct{}{}
		labels = append(labels, lbl)
	}
	if len(labels) == 0 {
		return spec.ID
	}
	if len(labels) > 4 {
		return strings.Join(labels[:4], ", ") + " +" + strconv.Itoa(len(labels)-4)
	}
	return strings.Join(labels, ", ")
}

func transcriptionPackMatchesQuery(spec transcription.PackSpec, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(spec.ID), q) {
		return true
	}
	for _, code := range spec.Languages {
		if offlineLanguageMatchesQuery(code, q) {
			return true
		}
		if strings.Contains(strings.ToLower(transcriptionLanguageLabel(code)), q) {
			return true
		}
		base := strings.ToLower(strings.Split(code, "-")[0])
		if meta, ok := transcriptionExtraLanguageNames[base]; ok {
			if strings.Contains(strings.ToLower(meta.english), q) || strings.Contains(strings.ToLower(meta.autonym), q) {
				return true
			}
		}
	}
	return false
}

func (s *settingsState) transcriptionSummary(cx *core.Scope) string {
	if s.app.transcriptionPrefs == nil || !s.app.transcriptionPrefs.Get().Enabled {
		return locales.TranscriptionStatusOff(cx)
	}
	if code := s.app.transcriptionPrefs.Get().Language; code != "" {
		return transcriptionLanguageLabel(code)
	}
	return locales.TranscriptionLanguageAuto(cx)
}

// transcriptionLanguageChoices lists one code per distinct language the
// catalog recognizes, common packs first, split by whether an installed pack
// serves it.
func transcriptionLanguageChoices(cat *transcription.Catalog) (downloaded, other []string) {
	commonIndex := make(map[string]int, len(transcriptionCommonPacks))
	for i, id := range transcriptionCommonPacks {
		commonIndex[id] = i
	}
	infos := cat.Packs()
	slices.SortStableFunc(infos, func(x, y transcription.PackInfo) int {
		ix, okX := commonIndex[x.ID]
		iy, okY := commonIndex[y.ID]
		switch {
		case okX && okY:
			return cmp.Compare(ix, iy)
		case okX:
			return -1
		case okY:
			return 1
		}
		return 0
	})

	type choice struct {
		code  string
		ready bool
	}
	choices := make([]choice, 0, len(infos))
	byLabel := make(map[string]int)
	for _, info := range infos {
		ready := info.Status == transcription.PackReady
		for _, code := range info.Languages {
			label := transcriptionLanguageLabel(code)
			if label == code {
				continue
			}
			if i, dup := byLabel[label]; dup {
				choices[i].ready = choices[i].ready || ready
				continue
			}
			byLabel[label] = len(choices)
			choices = append(choices, choice{code: code, ready: ready})
		}
	}
	for _, c := range choices {
		if c.ready {
			downloaded = append(downloaded, c.code)
		} else {
			other = append(other, c.code)
		}
	}
	return downloaded, other
}

func (a *App) transcriptionLanguageMenuItems(cx *core.Scope) []core.Node {
	item := func(code string) core.Node {
		return a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return transcriptionLanguageLabel(code) },
			func() bool { return a.transcriptionPrefs.Get().Language == code },
			func() { a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.Language = code }) },
		)
	}
	var list []core.Node
	section := func(heading func(*core.Scope) string, codes []string) {
		if len(codes) == 0 {
			return
		}
		list = append(list, a.adwContextMenuHeading(func() string { return heading(cx) }))
		for _, code := range codes {
			list = append(list, item(code))
		}
	}
	downloaded, other := transcriptionLanguageChoices(a.transcriptionCatalog)
	section(locales.TranscriptionLanguagesDownloaded, downloaded)
	section(locales.TranscriptionLanguagesNotDownloaded, other)
	return []core.Node{
		a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return locales.TranscriptionLanguageAuto(cx) },
			func() bool { return a.transcriptionPrefs.Get().Language == "" },
			func() { a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.Language = "" }) },
		),
		a.adwContextMenuSeparator(),
		core.Scroll{
			Style:    core.Style{MaxHeight: core.Pt(uiPt(280))},
			Children: list,
		},
	}
}

func transcriptionModelsSummary(cx *core.Scope, cat *transcription.Catalog, packs []modelPack) string {
	var count int
	for _, p := range packs {
		if p.Status == modelPackReady {
			count++
		}
	}
	if count == 0 {
		return locales.TranscriptionNoModels(cx)
	}
	return locales.TranscriptionInstalledSummary(cx, count, storageSize(cat.TotalDiskBytes()))
}

func (s *settingsState) transcriptionPage(cx *core.Scope) core.Node {
	a := s.app
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, nil, nil,
				core.View{
					Children: []core.Node{
						withTestID(
							a.lockableSwitch(cx, "transcription.enabled", a.adwSwitchRowFunc(cx,
								func() string { return locales.TranscriptionEnable(cx) },
								func() string { return locales.TranscriptionEnableDescription(cx) },
								func() bool { return a.transcriptionPrefs.Get().Enabled },
								nil,
								func(on bool) { a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.Enabled = on }) },
							), func() string { return locales.TranscriptionEnable(cx) }),
							"transcription-enable-row",
						),
						core.Show{
							When: func() bool { return a.transcriptionPrefs.Get().Enabled },
							Then: func(optCx *core.Scope) core.Node {
								return core.Group{
									hairline(a),
									a.adwSettingComboRow(optCx, "transcription.language",
										func() string { return locales.TranscriptionLanguage(optCx) },
										func() string {
											if code := a.transcriptionPrefs.Get().Language; code != "" {
												return transcriptionLanguageLabel(code)
											}
											return locales.TranscriptionLanguageAuto(optCx)
										},
										nil,
										"transcription-language",
										core.Dynamic(func(menuCx *core.Scope) core.Node {
											_ = s.transcriptionModelsRev.Get()
											return core.Group(a.transcriptionLanguageMenuItems(menuCx))
										}),
									),
									hairline(a),
									withTestID(
										a.lockableSwitch(optCx, "transcription.attach_on_send", a.adwSwitchRowFunc(optCx,
											func() string { return locales.TranscriptionAttachOnSend(optCx) },
											func() string { return locales.TranscriptionAttachOnSendDescription(optCx) },
											func() bool { return a.transcriptionPrefs.Get().AttachOnSend },
											nil,
											func(on bool) { a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.AttachOnSend = on }) },
										), func() string { return locales.TranscriptionAttachOnSend(optCx) }),
										"transcription-attach-on-send-row",
									),
									hairline(a),
									withTestID(
										a.adwActionRowFunc(optCx,
											func() string { return locales.TranscriptionModels(optCx) },
											func() string {
												_ = s.transcriptionModelsRev.Get()
												cat := a.transcriptionCatalog
												if cat == nil {
													return locales.TranscriptionModelsUnavailable(optCx)
												}
												return transcriptionModelsSummary(optCx, cat, transcriptionModelPacks(cat.Packs()))
											},
											a.adwChevronIcon(),
											func() { s.pushSubpage("transcription-models") },
										),
										"transcription-models-row",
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

func (s *settingsState) transcriptionModelsPage(cx *core.Scope) core.Node {
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
				Children: []core.Node{
					s.transcriptionModelSourceGroup(cx),
					s.transcriptionModelsSection(cx),
				},
			},
		},
	}
}

func (s *settingsState) transcriptionModelsSection(cx *core.Scope) core.Node {
	a := s.app
	cat := a.transcriptionCatalog
	if cat == nil {
		return a.adwPreferencesGroupFunc(
			cx,
			func() string { return locales.TranscriptionModels(cx) },
			func() string { return locales.TranscriptionModelsDescription(cx) },
			a.adwActionRowFunc(cx, func() string { return locales.TranscriptionModelsUnavailable(cx) }, nil, nil, nil),
		)
	}

	return a.modelPackListGroup(cx, modelPackList{
		TestIDPrefix: "transcription",
		Title:        locales.TranscriptionModels,
		Description:  locales.TranscriptionModelsDescription,
		Summary: func(cx *core.Scope, packs []modelPack) string {
			return transcriptionModelsSummary(cx, cat, packs)
		},
		ShowAll:    locales.TranscriptionShowAll,
		ShowCommon: locales.TranscriptionShowCommon,
		NoMatches:  locales.TranscriptionNoMatches,
		Common:     transcriptionCommonPacks,
		Packs:      func() []modelPack { return transcriptionModelPacks(cat.Packs()) },
		Matches: func(id, query string) bool {
			spec, ok := cat.Pack(id)
			return ok && transcriptionPackMatchesQuery(spec, query)
		},
		Install: func(ctx context.Context, id string, progress func(modelPackDownload)) error {
			return cat.InstallPack(ctx, id, func(p transcription.InstallProgress) {
				progress(modelPackDownload{fraction: p.Fraction, total: p.TotalBytes})
			})
		},
		Remove: cat.RemovePack,
		Changed: func() {
			s.transcriptionModelsRev.Update(func(n uint64) uint64 { return n + 1 })
		},
	})
}

func transcriptionModelPacks(infos []transcription.PackInfo) []modelPack {
	out := make([]modelPack, 0, len(infos))
	for _, info := range infos {
		status := modelPackNotInstalled
		switch info.Status {
		case transcription.PackReady:
			status = modelPackReady
		case transcription.PackDamaged:
			status = modelPackDamaged
		}
		out = append(out, modelPack{
			ID:            info.ID,
			Title:         transcriptionPackTitle(info.PackSpec),
			Status:        status,
			DiskBytes:     info.DiskBytes,
			DownloadBytes: info.DownloadBytes,
		})
	}
	return out
}

// transcriptionModelSourceGroup shows where the speech models come from,
// collapsed by default like the translation service info.
func (s *settingsState) transcriptionModelSourceGroup(cx *core.Scope) core.Node {
	a := s.app
	expanded := core.NewSignal(cx, false)
	modelHost := offlineSourceHost(transcription.DefaultBaseURL)
	return a.adwPreferencesGroupFunc(cx, nil, nil,
		core.View{
			Children: []core.Node{
				withTestID(
					a.adwActionRowFunc(
						cx,
						func() string { return locales.TranscriptionModelInfo(cx) },
						func() string { return locales.TranscriptionModelSourceSummary(cx) },
						adwRowTrailingIcon(core.Icon{
							SVGFunc: func() *core.SVG {
								if expanded.Get() {
									return lucide.ChevronUp()
								}
								return lucide.ChevronDown()
							},
							StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
						}),
						func() { expanded.Set(!expanded.GetUntracked()) },
					),
					"transcription-model-info-toggle",
				),
				core.Show{
					When: expanded.Get,
					Then: func(detailCx *core.Scope) core.Node {
						return core.Group{
							hairline(a),
							withTestID(
								a.adwActionRowFunc(
									detailCx,
									func() string { return locales.SettingsModelProject(detailCx) },
									func() string { return "TelegramMessenger/TinyASR" },
									a.adwExternalLinkIcon(),
									func() { detailCx.OpenURL(tinyasrProjectURL, nil) },
								),
								"transcription-model-source-project",
							),
							hairline(a),
							withTestID(
								a.adwActionRowFunc(
									detailCx,
									func() string { return locales.SettingsModelLicense(detailCx) },
									func() string { return tinyasrLicenseID },
									a.adwExternalLinkIcon(),
									func() { detailCx.OpenURL(tinyasrLicenseURL, nil) },
								),
								"transcription-model-source-license",
							),
							hairline(a),
							withTestID(
								a.adwMonoActionRowFunc(
									detailCx,
									func() string { return locales.SettingsModelServer(detailCx) },
									func() string { return modelHost },
									withTestID(
										a.adwIconButtonFunc(detailCx, lucide.Copy, func() string { return locales.SettingsModelCopyServer(detailCx) }, nil, func() {
											detailCx.SetClipboard(modelHost)
											a.showToast(locales.SettingsModelCopiedServer(detailCx))
										}),
										"transcription-model-source-copy-server",
									),
									nil,
								),
								"transcription-model-source-server",
							),
						}
					},
				},
			},
		},
	)
}

func (s *settingsState) transcriptionCacheGroup(cx *core.Scope) core.Node {
	a := s.app
	if a.transcriptionPrefs == nil {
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
				v := a.transcriptionPrefs.Get().CacheRetentionSeconds
				if v == 0 {
					v = defaultRetentionSeconds
				}
				return v == c.seconds
			},
			func() {
				a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.CacheRetentionSeconds = c.seconds })
			},
		))
	}

	return a.adwPreferencesGroupFunc(cx, func() string { return locales.TranscriptionCacheGroup(cx) }, nil,
		a.lockableSwitch(cx, "transcription.cache", a.adwSwitchRowFunc(cx,
			func() string { return locales.TranscriptionCache(cx) },
			func() string { return locales.TranscriptionCacheDescription(cx) },
			func() bool { return a.transcriptionPrefs.Get().CacheEnabled },
			nil,
			func(on bool) { a.saveTranscriptionPrefs(func(p *config.TranscriptionPrefs) { p.CacheEnabled = on }) },
		), func() string { return locales.TranscriptionCache(cx) }),
		a.adwSettingComboRow(cx, "transcription.cache_retention_seconds",
			func() string { return locales.TranscriptionCacheRetention(cx) },
			func() string {
				switch a.transcriptionPrefs.Get().CacheRetentionSeconds {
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
			func() bool { return !a.transcriptionPrefs.Get().CacheEnabled },
			"transcription-retention",
			retentionItems...,
		),
		a.adwActionRowFunc(cx,
			func() string { return locales.TranscriptionCacheClear(cx) },
			nil,
			withTestID(
				a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonDestructive, func() {
					a.clearTranscriptionCache()
					a.showToast(locales.TranscriptionCacheCleared(cx))
				}),
				"transcription-clear-cache",
			),
			nil,
		),
	)
}
