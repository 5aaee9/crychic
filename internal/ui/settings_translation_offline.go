// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
	"crychic/internal/translation/providers"
)

type offlineDownloadState struct {
	fraction   float64
	downloaded int64
	total      int64
}

type offlineLanguageMeta struct {
	autonym string
	english string
}

// offlineExtraLanguageNames provides native autonyms and English names for
// languages supported by Mozilla's translation models beyond the 20 built-in UI
// languages in translationLanguageOptions.
var offlineExtraLanguageNames = map[string]offlineLanguageMeta{
	"af": {autonym: "Afrikaans", english: "Afrikaans"},
	"az": {autonym: "Azərbaycan", english: "Azerbaijani"},
	"be": {autonym: "Беларуская", english: "Belarusian"},
	"bg": {autonym: "Български", english: "Bulgarian"},
	"bn": {autonym: "বাংলা", english: "Bengali"},
	"bs": {autonym: "Bosanski", english: "Bosnian"},
	"ca": {autonym: "Català", english: "Catalan"},
	"cs": {autonym: "Čeština", english: "Czech"},
	"da": {autonym: "Dansk", english: "Danish"},
	"el": {autonym: "Ελληνικά", english: "Greek"},
	"et": {autonym: "Eesti", english: "Estonian"},
	"eu": {autonym: "Euskara", english: "Basque"},
	"fa": {autonym: "فارسی", english: "Persian"},
	"fi": {autonym: "Suomi", english: "Finnish"},
	"gl": {autonym: "Galego", english: "Galician"},
	"gu": {autonym: "ગુજરાતી", english: "Gujarati"},
	"he": {autonym: "עברית", english: "Hebrew"},
	"hr": {autonym: "Hrvatski", english: "Croatian"},
	"hu": {autonym: "Magyar", english: "Hungarian"},
	"is": {autonym: "Íslenska", english: "Icelandic"},
	"kn": {autonym: "ಕನ್ನಡ", english: "Kannada"},
	"lt": {autonym: "Lietuvių", english: "Lithuanian"},
	"lv": {autonym: "Latviešu", english: "Latvian"},
	"ml": {autonym: "മലയാളം", english: "Malayalam"},
	"mr": {autonym: "मराठी", english: "Marathi"},
	"ms": {autonym: "Bahasa Melayu", english: "Malay"},
	"nb": {autonym: "Norsk bokmål", english: "Norwegian Bokmal"},
	"nn": {autonym: "Norsk nynorsk", english: "Norwegian Nynorsk"},
	"ro": {autonym: "Română", english: "Romanian"},
	"sk": {autonym: "Slovenčina", english: "Slovak"},
	"sl": {autonym: "Slovenščina", english: "Slovenian"},
	"sq": {autonym: "Shqip", english: "Albanian"},
	"sr": {autonym: "Српски", english: "Serbian"},
	"sv": {autonym: "Svenska", english: "Swedish"},
	"ta": {autonym: "தமிழ்", english: "Tamil"},
	"te": {autonym: "తెలుగు", english: "Telugu"},
	"tl": {autonym: "Tagalog", english: "Tagalog"},
	"ug": {autonym: "ئۇيغۇرچە", english: "Uyghur"},
	"ur": {autonym: "اردو", english: "Urdu"},
}

var offlineCommonEnglishNames = map[string]string{
	"zh-Hans": "Chinese Simplified",
	"zh-Hant": "Chinese Traditional",
	"ja":      "Japanese",
	"ko":      "Korean",
	"fr":      "French",
	"de":      "German",
	"es":      "Spanish",
	"pt":      "Portuguese",
	"ru":      "Russian",
	"it":      "Italian",
	"ar":      "Arabic",
	"hi":      "Hindi",
	"th":      "Thai",
	"vi":      "Vietnamese",
	"id":      "Indonesian",
	"nl":      "Dutch",
	"pl":      "Polish",
	"tr":      "Turkish",
	"uk":      "Ukrainian",
}

func offlineLanguageLabel(code string) string {
	for _, opt := range translationLanguageOptions {
		if opt.Code == code {
			return opt.Label
		}
	}
	if meta, ok := offlineExtraLanguageNames[code]; ok && meta.autonym != "" {
		return meta.autonym
	}
	return code
}

func offlineLanguageMatchesQuery(code, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(code), q) {
		return true
	}
	if strings.Contains(strings.ToLower(offlineLanguageLabel(code)), q) {
		return true
	}
	if eng, ok := offlineCommonEnglishNames[code]; ok && strings.Contains(strings.ToLower(eng), q) {
		return true
	}
	if meta, ok := offlineExtraLanguageNames[code]; ok && strings.Contains(strings.ToLower(meta.english), q) {
		return true
	}
	return false
}

func offlineCommonLanguages() []string {
	out := make([]string, 0, len(translationLanguageOptions))
	for _, opt := range translationLanguageOptions {
		if opt.Code == offline.PivotLanguage {
			continue
		}
		out = append(out, opt.Code)
	}
	return out
}

func (s *settingsState) translationOfflineModelsSection(cx *core.Scope, inventoryRev *core.Signal[int]) core.Node {
	a := s.app
	cat := a.offlineCatalog
	if cat == nil {
		return a.adwPreferencesGroupFunc(
			cx,
			func() string { return locales.TranslationOfflineModels(cx) },
			func() string { return locales.TranslationOfflineModelsDescription(cx) },
			a.adwActionRowFunc(cx, func() string { return locales.TranslationOfflineUnavailable(cx) }, nil, nil, nil),
		)
	}

	inventorySig := core.NewSignalFunc(cx, cat.Inventory(), nil)
	refreshingSig := core.NewSignal(cx, false)
	refreshErrSig := core.NewSignal(cx, "")
	showAllSig := core.NewSignal(cx, false)
	searchSig := core.NewSignal(cx, "")
	downloadsSig := core.NewSignalFunc(cx, map[string]offlineDownloadState{}, nil)
	rowErrorsSig := core.NewSignalFunc(cx, map[string]string{}, nil)

	cancels := make(map[string]context.CancelFunc)
	var refreshCancel context.CancelFunc
	var alive = true

	cx.Cleanup(func() {
		alive = false
		if refreshCancel != nil {
			refreshCancel()
			refreshCancel = nil
		}
		for lang, cancel := range cancels {
			cancel()
			delete(cancels, lang)
		}
	})

	reloadInventory := func() {
		inventorySig.Set(cat.Inventory())
		if inventoryRev != nil {
			inventoryRev.Set(inventoryRev.GetUntracked() + 1)
		}
	}

	setRowError := func(lang, msg string) {
		next := maps.Clone(rowErrorsSig.GetUntracked())
		if next == nil {
			next = make(map[string]string)
		}
		if msg == "" {
			delete(next, lang)
		} else {
			next[lang] = msg
		}
		rowErrorsSig.Set(next)
	}

	setDownload := func(lang string, st *offlineDownloadState) {
		next := maps.Clone(downloadsSig.GetUntracked())
		if next == nil {
			next = make(map[string]offlineDownloadState)
		}
		if st == nil {
			delete(next, lang)
		} else {
			next[lang] = *st
		}
		downloadsSig.Set(next)
	}

	triggerRefresh := func() {
		if refreshingSig.GetUntracked() {
			return
		}
		if refreshCancel != nil {
			refreshCancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		refreshCancel = cancel
		refreshingSig.Set(true)
		refreshErrSig.Set("")
		go func() {
			defer cancel()
			err := cat.Refresh(ctx)
			cx.Post(func() {
				if !alive {
					return
				}
				refreshCancel = nil
				refreshingSig.Set(false)
				if err != nil {
					if ctx.Err() == nil {
						refreshErrSig.Set(locales.TranslationOfflineRefreshFailed(cx))
					}
					return
				}
				reloadInventory()
			})
		}()
	}

	if len(cat.AvailableLanguages()) == 0 {
		triggerRefresh()
	}

	startInstall := func(lang string) {
		if _, busy := cancels[lang]; busy {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancels[lang] = cancel
		setRowError(lang, "")
		setDownload(lang, &offlineDownloadState{})

		go func() {
			defer cancel()
			lastPct := -1
			err := cat.Install(ctx, lang, func(p offline.InstallProgress) {
				pct := int(math.Round(p.Fraction * 100))
				if p.TotalBytes > 0 && pct == lastPct && p.Fraction < 1.0 {
					return
				}
				lastPct = pct
				st := offlineDownloadState{
					fraction:   p.Fraction,
					downloaded: p.DownloadedBytes,
					total:      p.TotalBytes,
				}
				cx.Post(func() {
					if !alive {
						return
					}
					if _, active := cancels[lang]; !active {
						return
					}
					setDownload(lang, &st)
				})
			})
			cx.Post(func() {
				if !alive {
					return
				}
				delete(cancels, lang)
				setDownload(lang, nil)
				reloadInventory()
				if err != nil && ctx.Err() == nil {
					setRowError(lang, locales.TranslationOfflineInstallFailed(cx))
				}
			})
		}()
	}

	cancelInstall := func(lang string) {
		if cancel, ok := cancels[lang]; ok {
			cancel()
			delete(cancels, lang)
			setDownload(lang, nil)
		}
	}

	removeLang := func(lang string) {
		if _, busy := cancels[lang]; busy {
			return
		}
		setRowError(lang, "")
		go func() {
			err := cat.Remove(lang)
			cx.Post(func() {
				if !alive {
					return
				}
				reloadInventory()
				if err != nil {
					setRowError(lang, locales.TranslationOfflineRemoveFailed(cx))
				}
			})
		}()
	}

	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
			},
		}
	}

	summaryTitle := func() string {
		items := inventorySig.Get()
		var count int
		var disk int64
		for _, info := range items {
			if info.Status == offline.ModelReady {
				count++
			}
			disk += info.DiskBytes
		}
		if count == 0 {
			return locales.TranslationOfflineNoModels(cx)
		}
		return locales.TranslationOfflineInstalledSummary(cx, count, storageSize(disk))
	}

	summarySuffix := core.Show{
		When: refreshingSig.Get,
		Then: func(*core.Scope) core.Node {
			return adwRowTrailingIcon(nsui.Spinner{
				Size:      uiPt(14),
				LineWidth: uiPt(2),
				Tint:      func() core.Color { return a.roles().Accent },
			})
		},
		Else: func(btnCx *core.Scope) core.Node {
			return withTestID(
				a.adwIconButtonFunc(
					btnCx,
					lucide.RefreshCw,
					func() string { return locales.TranslationOfflineRefresh(btnCx) },
					nil,
					triggerRefresh,
				),
				"offline-models-refresh",
			)
		},
	}

	commonOrder := offlineCommonLanguages()
	commonIndex := make(map[string]int, len(commonOrder))
	for i, code := range commonOrder {
		commonIndex[code] = i
	}

	hasExtraLanguages := func() bool {
		for _, info := range inventorySig.Get() {
			if _, ok := commonIndex[info.Language]; !ok {
				return true
			}
		}
		return false
	}

	buildRow := func(rowCx *core.Scope, info offline.LanguageInfo) core.Node {
		lang := info.Language
		status := info.Status
		diskBytes := info.DiskBytes
		downloadBytes := info.DownloadBytes

		subtitle := func() string {
			if st, downloading := downloadsSig.Get()[lang]; downloading {
				pct := int(math.Round(st.fraction * 100))
				return locales.TranslationOfflineDownloading(rowCx, strconv.Itoa(pct))
			}
			if msg := rowErrorsSig.Get()[lang]; msg != "" {
				return msg
			}
			switch status {
			case offline.ModelReady:
				return storageSize(diskBytes)
			case offline.ModelDamaged:
				return locales.TranslationOfflineDamaged(rowCx)
			default:
				if downloadBytes > 0 {
					return locales.TranslationOfflineDownloadSize(rowCx, storageSize(downloadBytes))
				}
				return ""
			}
		}

		suffix := core.Show{
			When: func() bool {
				_, downloading := downloadsSig.Get()[lang]
				return downloading
			},
			Then: func(dlCx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(6),
						FlexShrink: core.NoShrink,
					},
					Children: []core.Node{
						nsui.ProgressRing{
							Size:      uiPt(18),
							LineWidth: uiPt(2),
							Indeterminate: func() bool {
								st, ok := downloadsSig.Get()[lang]
								return !ok || st.total <= 0
							},
							Value: func() float32 {
								st, ok := downloadsSig.Get()[lang]
								if !ok || st.total <= 0 {
									return 0
								}
								return float32(st.fraction * 100)
							},
							LabelFunc: func() string {
								st := downloadsSig.Get()[lang]
								return locales.TranslationOfflineDownloading(dlCx, strconv.Itoa(int(math.Round(st.fraction*100))))
							},
						},
						withTestID(
							a.adwIconButtonFunc(
								dlCx,
								lucide.X,
								func() string { return locales.TranslationOfflineCancel(dlCx) },
								nil,
								func() { cancelInstall(lang) },
							),
							"offline-model-cancel-"+lang,
						),
					},
				}
			},
			Else: func(idleCx *core.Scope) core.Node {
				switch status {
				case offline.ModelReady:
					return withTestID(
						a.adwIconButtonFunc(
							idleCx,
							lucide.Trash,
							func() string { return locales.TranslationOfflineRemove(idleCx) },
							nil,
							func() { removeLang(lang) },
						),
						"offline-model-remove-"+lang,
					)
				case offline.ModelDamaged:
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(4),
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							withTestID(
								a.adwCompactButton(
									idleCx,
									func() string { return locales.TranslationOfflineRepair(idleCx) },
									adwButtonFlat,
									func() { startInstall(lang) },
								),
								"offline-model-repair-"+lang,
							),
							withTestID(
								a.adwIconButtonFunc(
									idleCx,
									lucide.Trash,
									func() string { return locales.TranslationOfflineRemove(idleCx) },
									nil,
									func() { removeLang(lang) },
								),
								"offline-model-remove-"+lang,
							),
						},
					}
				default:
					return withTestID(
						a.adwIconButtonFunc(
							idleCx,
							lucide.Download,
							func() string { return locales.TranslationOfflineDownload(idleCx) },
							nil,
							func() { startInstall(lang) },
						),
						"offline-model-download-"+lang,
					)
				}
			},
		}

		return withTestID(
			a.adwActionRowFunc(
				rowCx,
				func() string { return offlineLanguageLabel(lang) },
				subtitle,
				suffix,
				nil,
			),
			"offline-model-row-"+lang,
		)
	}

	return a.adwPreferencesGroupFunc(
		cx,
		func() string { return locales.TranslationOfflineModels(cx) },
		func() string { return locales.TranslationOfflineModelsDescription(cx) },
		core.View{
			Children: []core.Node{
				withTestID(
					a.adwActionRowFunc(cx, summaryTitle, refreshErrSig.Get, summarySuffix, nil),
					"offline-models-summary",
				),
				core.Show{
					When: showAllSig.Get,
					Then: func(searchCx *core.Scope) core.Node {
						return core.Group{
							hairline(),
							withTestID(
								a.adwSearchField(
									searchCx,
									searchSig,
									func() string { return locales.TranslationOfflineSearchPlaceholder(searchCx) },
									func() string { return locales.TranslationOfflineSearchPlaceholder(searchCx) },
									false,
									nil,
									func(v string) { searchSig.Set(v) },
									core.Edges{Left: uiPt(12), Top: uiPt(8), Right: uiPt(12), Bottom: uiPt(8)},
								),
								"offline-models-search",
							),
						}
					},
				},
				core.Dynamic(func(listCx *core.Scope) core.Node {
					items := inventorySig.Get()
					showAll := showAllSig.Get()
					query := ""
					if showAll {
						query = searchSig.Get()
					}

					byLang := make(map[string]offline.LanguageInfo, len(items))
					for _, info := range items {
						byLang[info.Language] = info
					}

					var visible []offline.LanguageInfo
					seen := make(map[string]struct{}, len(items)+len(commonOrder))

					if showAll {
						for _, code := range commonOrder {
							info, ok := byLang[code]
							if !ok {
								info = offline.LanguageInfo{Language: code, Status: offline.ModelNotInstalled}
							}
							if offlineLanguageMatchesQuery(info.Language, query) {
								visible = append(visible, info)
							}
							seen[code] = struct{}{}
						}
						for _, info := range items {
							if _, dup := seen[info.Language]; dup {
								continue
							}
							if offlineLanguageMatchesQuery(info.Language, query) {
								visible = append(visible, info)
							}
							seen[info.Language] = struct{}{}
						}
					} else {
						for _, code := range commonOrder {
							info, ok := byLang[code]
							if !ok {
								info = offline.LanguageInfo{Language: code, Status: offline.ModelNotInstalled}
							}
							visible = append(visible, info)
							seen[code] = struct{}{}
						}
						// Always keep installed or damaged extra languages visible.
						for _, info := range items {
							if _, dup := seen[info.Language]; dup {
								continue
							}
							if info.Status != offline.ModelNotInstalled {
								visible = append(visible, info)
								seen[info.Language] = struct{}{}
							}
						}
					}

					slices.SortStableFunc(visible, func(x, y offline.LanguageInfo) int {
						rx := offlineRowSortRank(x.Status)
						ry := offlineRowSortRank(y.Status)
						if rx != ry {
							return cmp.Compare(rx, ry)
						}
						ix, okX := commonIndex[x.Language]
						iy, okY := commonIndex[y.Language]
						if okX && okY {
							return cmp.Compare(ix, iy)
						}
						if okX != okY {
							if okX {
								return -1
							}
							return 1
						}
						return strings.Compare(x.Language, y.Language)
					})

					if len(visible) == 0 {
						return core.Group{
							hairline(),
							a.adwActionRowFunc(listCx, func() string { return locales.TranslationOfflineNoMatches(listCx) }, nil, nil, nil),
						}
					}

					nodes := make(core.Group, 0, len(visible)*2)
					for _, info := range visible {
						nodes = append(nodes, hairline(), buildRow(listCx, info))
					}
					return nodes
				}),
				core.Show{
					When: func() bool { return showAllSig.Get() || hasExtraLanguages() },
					Then: func(toggleCx *core.Scope) core.Node {
						return core.Group{
							hairline(),
							withTestID(
								a.adwActionRowFunc(
									toggleCx,
									func() string {
										if showAllSig.Get() {
											return locales.TranslationOfflineShowCommon(toggleCx)
										}
										return locales.TranslationOfflineShowAll(toggleCx)
									},
									nil,
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
										},
									}),
									func() {
										next := !showAllSig.GetUntracked()
										if !next {
											searchSig.Set("")
										}
										showAllSig.Set(next)
									},
								),
								"offline-models-toggle-all",
							),
						}
					},
				},
			},
		},
	)
}

var newOfflineTestProvider = func(cat *offline.Catalog, rt *offline.Runtime) translation.Provider {
	return providers.NewOffline(cat, rt)
}

func offlineInstalledLanguages(cat *offline.Catalog) []string {
	out := []string{offline.PivotLanguage}
	if cat == nil {
		return out
	}
	commonOrder := offlineCommonLanguages()
	commonIndex := make(map[string]int, len(commonOrder))
	for i, code := range commonOrder {
		commonIndex[code] = i
	}
	var ready []string
	for _, info := range cat.Inventory() {
		if info.Status == offline.ModelReady && info.Language != offline.PivotLanguage {
			ready = append(ready, info.Language)
		}
	}
	slices.SortStableFunc(ready, func(x, y string) int {
		ix, okX := commonIndex[x]
		iy, okY := commonIndex[y]
		if okX && okY {
			return cmp.Compare(ix, iy)
		}
		if okX != okY {
			if okX {
				return -1
			}
			return 1
		}
		return strings.Compare(x, y)
	})
	return append(out, ready...)
}

func defaultOfflineTestTarget(preferred translation.Language, installed []string) string {
	pref := string(preferred)
	if slices.Contains(installed, pref) {
		return pref
	}
	for _, code := range installed {
		if code != offline.PivotLanguage {
			return code
		}
	}
	if len(installed) > 0 {
		return installed[0]
	}
	return offline.PivotLanguage
}

func defaultOfflineTestSource(target string, installed []string) string {
	if target != offline.PivotLanguage && slices.Contains(installed, offline.PivotLanguage) {
		return offline.PivotLanguage
	}
	for _, code := range installed {
		if code != target {
			return code
		}
	}
	if len(installed) > 0 {
		return installed[0]
	}
	return offline.PivotLanguage
}

const (
	offlineModelProjectURL = "https://www.mozilla.org/firefox/features/translate/"
	offlineModelLicenseID  = "MPL-2.0"
	offlineModelLicenseURL = "https://www.mozilla.org/MPL/2.0/"
)

func offlineSourceHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return rawURL
	}
	return u.Host
}

func (s *settingsState) translationOfflineServiceInfoDetails(detailCx *core.Scope) core.Node {
	a := s.app
	modelHost := offlineSourceHost(offline.DefaultAttachmentBaseURL)
	catalogHost := offlineSourceHost(offline.DefaultRecordsURL)

	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
			},
		}
	}

	copyHost := func(btnCx *core.Scope, host string) {
		btnCx.SetClipboard(host)
		a.showToast(locales.TranslationOfflineCopiedServer(btnCx))
	}

	return core.Group{
		hairline(),
		withTestID(
			a.adwActionRowFunc(
				detailCx,
				func() string { return locales.TranslationOfflineModelProject(detailCx) },
				func() string { return locales.TranslationOfflineModelProjectName(detailCx) },
				a.adwExternalLinkIcon(),
				func() { detailCx.OpenURL(offlineModelProjectURL, nil) },
			),
			"offline-model-source-project",
		),
		hairline(),
		withTestID(
			a.adwActionRowFunc(
				detailCx,
				func() string { return locales.TranslationOfflineModelLicense(detailCx) },
				func() string { return offlineModelLicenseID },
				a.adwExternalLinkIcon(),
				func() { detailCx.OpenURL(offlineModelLicenseURL, nil) },
			),
			"offline-model-source-license",
		),
		hairline(),
		withTestID(
			a.adwMonoActionRowFunc(
				detailCx,
				func() string { return locales.TranslationOfflineModelServer(detailCx) },
				func() string { return modelHost },
				withTestID(
					a.adwIconButtonFunc(
						detailCx,
						lucide.Copy,
						func() string { return locales.TranslationOfflineCopyServer(detailCx) },
						nil,
						func() { copyHost(detailCx, modelHost) },
					),
					"offline-model-source-copy-model-server",
				),
				nil,
			),
			"offline-model-source-model-server",
		),
		hairline(),
		withTestID(
			a.adwMonoActionRowFunc(
				detailCx,
				func() string { return locales.TranslationOfflineCatalogServer(detailCx) },
				func() string { return catalogHost },
				withTestID(
					a.adwIconButtonFunc(
						detailCx,
						lucide.Copy,
						func() string { return locales.TranslationOfflineCopyServer(detailCx) },
						nil,
						func() { copyHost(detailCx, catalogHost) },
					),
					"offline-model-source-copy-catalog-server",
				),
				nil,
			),
			"offline-model-source-catalog-server",
		),
	}
}

func offlineRowSortRank(status offline.ModelStatus) int {
	switch status {
	case offline.ModelDamaged:
		return 0
	case offline.ModelReady:
		return 1
	default:
		return 2
	}
}
