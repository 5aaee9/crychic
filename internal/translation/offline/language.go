// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package offline manages local Bergamot translation models from Mozilla
// Firefox Remote Settings, offline language detection, and engine lifecycle.
package offline

import (
	"fmt"
	"strings"

	"golang.org/x/text/language"
)

// PivotLanguage is the hub language used for two-hop offline translation routes.
const PivotLanguage = "en"

// PairKey identifies one directed translation model pair.
type PairKey struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// String returns the canonical hyphenated pair name, such as "en-zh-Hans".
func (p PairKey) String() string {
	return p.Source + "-" + p.Target
}

// DirName returns the directory name expected by bergamot-go under the models root.
func (p PairKey) DirName() string {
	return p.String()
}

// NormalizeLanguage converts a BCP 47 tag to the canonical code used by
// Mozilla translations-models-v2 and bergamot-go. Chinese scripts are kept
// strictly distinct: zh-TW/zh-HK/zh-MO map to zh-Hant and never to zh-Hans.
func NormalizeLanguage(code string) (string, error) {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return "", fmt.Errorf("offline: empty language tag")
	}
	tag, err := language.Parse(trimmed)
	if err != nil || tag == language.Und {
		return "", fmt.Errorf("offline: invalid language tag %q", code)
	}
	base, _ := tag.Base()
	switch base.String() {
	case "zh":
		script, _ := tag.Script()
		if script.String() == "Hant" {
			return "zh-Hant", nil
		}
		return "zh-Hans", nil
	case "no":
		return "nb", nil
	case "fil":
		return "tl", nil
	default:
		return base.String(), nil
	}
}

// RequiredPairs returns the directed model pairs needed to translate from
// normalized source to normalized target, pivoting through English when neither
// side is English. Same-language pairs require no model.
func RequiredPairs(src, tgt string) []PairKey {
	if src == "" || tgt == "" || src == tgt {
		return nil
	}
	if src == PivotLanguage || tgt == PivotLanguage {
		return []PairKey{{Source: src, Target: tgt}}
	}
	return []PairKey{
		{Source: src, Target: PivotLanguage},
		{Source: PivotLanguage, Target: tgt},
	}
}

// LanguageDirections returns the standard bidirectional pairs for a non-English language.
func LanguageDirections(lang string) []PairKey {
	if lang == "" || lang == PivotLanguage {
		return nil
	}
	return []PairKey{
		{Source: PivotLanguage, Target: lang},
		{Source: lang, Target: PivotLanguage},
	}
}
