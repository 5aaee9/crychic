// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
	"crychic/internal/translation/providers"
)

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

	commonOrder := offlineCommonLanguages()
	return a.modelPackListGroup(cx, modelPackList{
		TestIDPrefix: "offline",
		Title:        locales.TranslationOfflineModels,
		Description:  locales.TranslationOfflineModelsDescription,
		Summary: func(cx *core.Scope, packs []modelPack) string {
			var count int
			var disk int64
			for _, p := range packs {
				if p.Status == modelPackReady {
					count++
				}
				disk += p.DiskBytes
			}
			if count == 0 {
				return locales.TranslationOfflineNoModels(cx)
			}
			return locales.TranslationOfflineInstalledSummary(cx, count, storageSize(disk))
		},
		ShowAll:    locales.TranslationOfflineShowAll,
		ShowCommon: locales.TranslationOfflineShowCommon,
		NoMatches:  locales.TranslationOfflineNoMatches,
		Common:     commonOrder,
		Packs:      func() []modelPack { return offlineModelPacks(cat.Inventory(), commonOrder) },
		Matches:    offlineLanguageMatchesQuery,
		Install: func(ctx context.Context, lang string, progress func(modelPackDownload)) error {
			return cat.Install(ctx, lang, func(p offline.InstallProgress) {
				progress(modelPackDownload{fraction: p.Fraction, total: p.TotalBytes})
			})
		},
		Remove: cat.Remove,
		Changed: func() {
			if inventoryRev != nil {
				inventoryRev.Set(inventoryRev.GetUntracked() + 1)
			}
		},
		Refresh: &modelPackRefresh{
			Run:    cat.Refresh,
			OnOpen: len(cat.AvailableLanguages()) == 0,
			Label:  locales.TranslationOfflineRefresh,
			Failed: locales.TranslationOfflineRefreshFailed,
		},
	})
}

// offlineModelPacks lists every common language, installed or not, followed by
// the other languages the catalog knows.
func offlineModelPacks(items []offline.LanguageInfo, commonOrder []string) []modelPack {
	byLang := make(map[string]offline.LanguageInfo, len(items))
	for _, info := range items {
		byLang[info.Language] = info
	}
	out := make([]modelPack, 0, len(items)+len(commonOrder))
	add := func(info offline.LanguageInfo) {
		status := modelPackNotInstalled
		switch info.Status {
		case offline.ModelReady:
			status = modelPackReady
		case offline.ModelDamaged:
			status = modelPackDamaged
		}
		out = append(out, modelPack{
			ID:            info.Language,
			Title:         offlineLanguageLabel(info.Language),
			Status:        status,
			DiskBytes:     info.DiskBytes,
			DownloadBytes: info.DownloadBytes,
		})
	}
	for _, code := range commonOrder {
		info, ok := byLang[code]
		if !ok {
			info = offline.LanguageInfo{Language: code, Status: offline.ModelNotInstalled}
		}
		add(info)
		delete(byLang, code)
	}
	for _, info := range items {
		if _, extra := byLang[info.Language]; extra {
			add(info)
		}
	}
	return out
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

	copyHost := func(btnCx *core.Scope, host string) {
		btnCx.SetClipboard(host)
		a.showToast(locales.SettingsModelCopiedServer(btnCx))
	}

	return core.Group{
		hairline(a),
		withTestID(
			a.adwActionRowFunc(
				detailCx,
				func() string { return locales.SettingsModelProject(detailCx) },
				func() string { return locales.TranslationOfflineModelProjectName(detailCx) },
				a.adwExternalLinkIcon(),
				func() { detailCx.OpenURL(offlineModelProjectURL, nil) },
			),
			"offline-model-source-project",
		),
		hairline(a),
		withTestID(
			a.adwActionRowFunc(
				detailCx,
				func() string { return locales.SettingsModelLicense(detailCx) },
				func() string { return offlineModelLicenseID },
				a.adwExternalLinkIcon(),
				func() { detailCx.OpenURL(offlineModelLicenseURL, nil) },
			),
			"offline-model-source-license",
		),
		hairline(a),
		withTestID(
			a.adwMonoActionRowFunc(
				detailCx,
				func() string { return locales.SettingsModelServer(detailCx) },
				func() string { return modelHost },
				withTestID(
					a.adwIconButtonFunc(
						detailCx,
						lucide.Copy,
						func() string { return locales.SettingsModelCopyServer(detailCx) },
						nil,
						func() { copyHost(detailCx, modelHost) },
					),
					"offline-model-source-copy-model-server",
				),
				nil,
			),
			"offline-model-source-model-server",
		),
		hairline(a),
		withTestID(
			a.adwMonoActionRowFunc(
				detailCx,
				func() string { return locales.TranslationOfflineCatalogServer(detailCx) },
				func() string { return catalogHost },
				withTestID(
					a.adwIconButtonFunc(
						detailCx,
						lucide.Copy,
						func() string { return locales.SettingsModelCopyServer(detailCx) },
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
