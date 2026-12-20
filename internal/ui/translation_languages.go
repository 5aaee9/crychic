// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

type translationLanguageOption struct {
	Code  string
	Label string
}

// translationLanguageOptions lists common translation languages by BCP 47 tag
// and native autonym, matching the interface language picker.
var translationLanguageOptions = []translationLanguageOption{
	{Code: "zh-Hans", Label: "简体中文"},
	{Code: "zh-Hant", Label: "繁體中文"},
	{Code: "en", Label: "English"},
	{Code: "ja", Label: "日本語"},
	{Code: "ko", Label: "한국어"},
	{Code: "fr", Label: "Français"},
	{Code: "de", Label: "Deutsch"},
	{Code: "es", Label: "Español"},
	{Code: "pt", Label: "Português"},
	{Code: "ru", Label: "Русский"},
	{Code: "it", Label: "Italiano"},
	{Code: "ar", Label: "العربية"},
	{Code: "hi", Label: "हिन्दी"},
	{Code: "th", Label: "ไทย"},
	{Code: "vi", Label: "Tiếng Việt"},
	{Code: "id", Label: "Bahasa Indonesia"},
	{Code: "nl", Label: "Nederlands"},
	{Code: "pl", Label: "Polski"},
	{Code: "tr", Label: "Türkçe"},
	{Code: "uk", Label: "Українська"},
}

func translationLanguageLabel(code string) string {
	for _, opt := range translationLanguageOptions {
		if opt.Code == code {
			return opt.Label
		}
	}
	return code
}

func (a *App) translationLanguageMenuItems(
	selected func() string,
	emptyLabel func() string,
	onSelect func(string),
) []core.Node {
	list := make([]core.Node, 0, len(translationLanguageOptions))
	for _, opt := range translationLanguageOptions {
		code := opt.Code
		label := opt.Label
		list = append(list, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return label },
			func() bool { return selected() == code },
			func() { onSelect(code) },
		))
	}
	return []core.Node{
		a.adwContextMenuRadioItemFunc(
			nil,
			emptyLabel,
			func() bool { return selected() == "" },
			func() { onSelect("") },
		),
		a.adwContextMenuSeparator(),
		core.Scroll{
			Style:    core.Style{MaxHeight: core.Pt(uiPt(240))},
			Children: list,
		},
	}
}
