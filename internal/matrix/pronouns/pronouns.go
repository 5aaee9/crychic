// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pronouns reads, cleans, and converts the pronouns profile field:
// the MSC4592 summary object and the legacy MSC4247 array.
package pronouns

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"crychic/internal/msc"
)

var (
	pronounsSummaryPath = gjson.Escape(msc.Pronouns.Unstable) + ".summary"
	legacyPronounsPath  = gjson.Escape(msc.LegacyPronouns.Unstable)
)

// MaxLength is the character limit MSC4592 puts on the summary, both when
// setting and when rendering it.
const MaxLength = 40

var ErrTooLong = errors.New("pronouns are longer than 40 characters")

// Clean makes raw safe to show: valid UTF-8, plain single-line text, trimmed
// and limited to MaxLength characters. It never parses markup.
func Clean(raw string) string {
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			if unicode.IsSpace(r) {
				return ' '
			}
			return -1
		}
		return r
	}, raw)
	cleaned := strings.Join(strings.Fields(raw), " ")
	rs := []rune(cleaned)
	if len(rs) > MaxLength {
		rs = rs[:MaxLength]
	}
	return strings.TrimSpace(string(rs))
}

// Validate checks the MSC4592 length limit. Control characters and invalid
// UTF-8 are cleaned later rather than rejected.
func Validate(raw string) error {
	if utf8.RuneCountInString(raw) > MaxLength {
		return ErrTooLong
	}
	return nil
}

// FromMap extracts pronouns from a profile response or event content map.
// Only the unstable fields are read: both proposals are unmerged and use the
// same stable m.pronouns key with incompatible shapes.
func FromMap(fields map[string]any) string {
	// MSC4592 pronouns, the current format.
	if raw, ok := fields[msc.Pronouns.Unstable]; ok {
		if obj, ok := raw.(map[string]any); ok {
			summary, _ := obj["summary"].(string)
			if cleaned := Clean(summary); cleaned != "" {
				return cleaned
			}
		}
	}

	// MSC4247 pronouns, deprecated, kept for compatibility.
	entries, ok := fields[msc.LegacyPronouns.Unstable].([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, entry := range entries {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		summary, _ := obj["summary"].(string)
		cleaned := Clean(summary)
		if cleaned == "" || slices.Contains(parts, cleaned) {
			continue
		}
		parts = append(parts, cleaned)
	}
	if len(parts) == 0 {
		return ""
	}
	return Clean(strings.Join(parts, " "))
}

// FromJSON extracts pronouns directly from raw JSON event content without
// unmarshaling the full object into a map.
func FromJSON(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if summary := gjson.GetBytes(raw, pronounsSummaryPath); summary.Type == gjson.String {
		if cleaned := Clean(summary.Str); cleaned != "" {
			return cleaned
		}
	}
	entries := gjson.GetBytes(raw, legacyPronounsPath)
	if !entries.IsArray() {
		return ""
	}
	var parts []string
	entries.ForEach(func(_, entry gjson.Result) bool {
		if summary := entry.Get("summary"); summary.Type == gjson.String {
			if cleaned := Clean(summary.Str); cleaned != "" && !slices.Contains(parts, cleaned) {
				parts = append(parts, cleaned)
			}
		}
		return true
	})
	if len(parts) == 0 {
		return ""
	}
	return Clean(strings.Join(parts, " "))
}
