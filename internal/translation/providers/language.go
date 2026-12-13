// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"strings"

	"golang.org/x/text/language"

	"crychic/internal/translation"
)

func serviceLanguage(value translation.Language, providerID string) (string, error) {
	if value == "" {
		return "", nil
	}
	tag, err := language.Parse(string(value))
	if err != nil || tag == language.Und {
		return "", &translation.Error{Kind: translation.ErrorUnsupportedLanguage, ProviderID: providerID}
	}
	canonical := tag.String()
	if providerID == DeepLID || providerID == DeepLXID {
		base, _ := tag.Base()
		if base.String() == "zh" {
			script, _ := tag.Script()
			if providerID == DeepLXID {
				return "ZH", nil
			}
			if script.String() == "Hant" {
				return "ZH-HANT", nil
			}
			return "ZH-HANS", nil
		}
		if base.String() == "en" || base.String() == "pt" {
			return strings.ToUpper(canonical), nil
		}
		return strings.ToUpper(base.String()), nil
	}
	if strings.HasPrefix(canonical, "zh") {
		script, _ := tag.Script()
		if providerID == GoogleWebID || providerID == GoogleCloudID {
			if script.String() == "Hant" {
				return "zh-TW", nil
			}
			return "zh-CN", nil
		}
		if script.String() == "Hant" {
			return "zh-Hant", nil
		}
		return "zh-Hans", nil
	}
	base, _ := tag.Base()
	switch base.String() {
	case "pt", "sr":
		return canonical, nil
	default:
		return base.String(), nil
	}
}

func detectedLanguage(value string) translation.Language {
	switch strings.ToLower(value) {
	case "zh-cn":
		return "zh-Hans"
	case "zh-tw":
		return "zh-Hant"
	}
	tag, err := language.Parse(value)
	if err != nil || tag == language.Und {
		return ""
	}
	return translation.Language(tag.String())
}
