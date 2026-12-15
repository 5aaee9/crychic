// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"slices"
	"testing"
)

func TestNormalizeLanguage(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"en", "en"},
		{"EN-US", "en"},
		{"en_GB", "en"},
		{"ja-JP", "ja"},
		{"ko-KR", "ko"},
		{"pt-BR", "pt"},
		{"zh", "zh-Hans"},
		{"zh-CN", "zh-Hans"},
		{"zh_cn", "zh-Hans"},
		{"zh-SG", "zh-Hans"},
		{"zh-Hans", "zh-Hans"},
		{"zh-Hans-HK", "zh-Hans"},
		{"zh-TW", "zh-Hant"},
		{"zh_TW", "zh-Hant"},
		{"zh-HK", "zh-Hant"},
		{"zh-MO", "zh-Hant"},
		{"zh-Hant", "zh-Hant"},
		{"zh-Hant-CN", "zh-Hant"},
		{"no", "nb"},
		{"nb-NO", "nb"},
		{"fil", "tl"},
		{"iw", "he"},
	}
	for _, tc := range tests {
		got, err := NormalizeLanguage(tc.in)
		if err != nil {
			t.Errorf("NormalizeLanguage(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "und", "123", "en--us", "!@#"} {
		if got, err := NormalizeLanguage(bad); err == nil {
			t.Errorf("NormalizeLanguage(%q) = %q, want error", bad, got)
		}
	}
}

func TestRequiredPairs(t *testing.T) {
	if got := RequiredPairs("en", "en"); len(got) != 0 {
		t.Fatalf("same language RequiredPairs = %v, want empty", got)
	}
	if got := RequiredPairs("en", "zh-Hant"); !slices.Equal(got, []PairKey{{Source: "en", Target: "zh-Hant"}}) {
		t.Fatalf("direct RequiredPairs = %v", got)
	}
	if got := RequiredPairs("ja", "zh-Hant"); !slices.Equal(got, []PairKey{
		{Source: "ja", Target: "en"},
		{Source: "en", Target: "zh-Hant"},
	}) {
		t.Fatalf("pivot RequiredPairs = %v", got)
	}
	if got := LanguageDirections("en"); len(got) != 0 {
		t.Fatalf("LanguageDirections(en) = %v, want empty", got)
	}
	if got := LanguageDirections("ja"); !slices.Equal(got, []PairKey{
		{Source: "en", Target: "ja"},
		{Source: "ja", Target: "en"},
	}) {
		t.Fatalf("LanguageDirections(ja) = %v", got)
	}
}
