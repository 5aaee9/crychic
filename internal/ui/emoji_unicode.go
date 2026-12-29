// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

type unicodeEmojiItem struct {
	key      string
	category base.EmojiCategory
	isHeader bool
	emoji    base.Emoji
}

func filterRecentUnicodeEmojis(recent []string, langs []string) []base.Emoji {
	if len(recent) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(recent))
	out := make([]base.Emoji, 0, len(recent))
	for _, s := range recent {
		if s == "" {
			continue
		}
		em, ok := base.EmojiByString(s, langs...)
		if !ok {
			continue
		}
		if _, dup := seen[em.Emoji]; dup {
			continue
		}
		seen[em.Emoji] = struct{}{}
		em.Category = base.EmojiRecent
		out = append(out, em)
	}
	return out
}

func buildUnicodeEmojiItems(recent []string, query string, langs []string) []unicodeEmojiItem {
	tile := func(em base.Emoji) unicodeEmojiItem {
		key := em.Emoji
		if em.Category == base.EmojiRecent {
			key = "recent:" + key
		}
		return unicodeEmojiItem{key: key, category: em.Category, emoji: em}
	}
	if query = strings.TrimSpace(query); query != "" {
		found := base.SearchEmojis(query, langs...)
		items := make([]unicodeEmojiItem, len(found))
		for i, em := range found {
			items[i] = tile(em)
		}
		return items
	}

	var items []unicodeEmojiItem
	addCategory := func(category base.EmojiCategory, emojis []base.Emoji) {
		if len(emojis) == 0 {
			return
		}
		items = append(items, unicodeEmojiItem{key: "hdr:" + emojiCategoryName(category), category: category, isHeader: true})
		for _, em := range emojis {
			items = append(items, tile(em))
		}
	}
	addCategory(base.EmojiRecent, filterRecentUnicodeEmojis(recent, langs))
	for _, category := range base.EmojiCategories() {
		addCategory(category, base.EmojisInCategory(category, langs...))
	}
	return items
}

func headerIndexForUnicodeCategory(items []unicodeEmojiItem, category base.EmojiCategory) int {
	for i := range items {
		if items[i].isHeader && items[i].category == category {
			return i
		}
	}
	return -1
}

func unicodeCategoryIcon(cat base.EmojiCategory) func() *core.SVG {
	switch cat {
	case base.EmojiRecent:
		return lucide.Clock
	case base.EmojiSmileys:
		return lucide.FaceSlightlySmiling
	case base.EmojiPeople:
		return lucide.Hand
	case base.EmojiAnimals:
		return lucide.PawPrint
	case base.EmojiFood:
		return lucide.Utensils
	case base.EmojiTravel:
		return lucide.Plane
	case base.EmojiActivities:
		return lucide.Trophy
	case base.EmojiObjects:
		return lucide.Lightbulb
	case base.EmojiSymbols:
		return lucide.Heart
	case base.EmojiFlags:
		return lucide.Flag
	default:
		return lucide.FaceSlightlySmiling
	}
}

func parseEmojiSkinTone(v int) base.EmojiSkinTone {
	if v < int(base.SkinToneDefault) || v > int(base.SkinToneDark) {
		return base.SkinToneDefault
	}
	return base.EmojiSkinTone(v)
}

func skinToneSwatchColor(tone base.EmojiSkinTone) core.Color {
	switch tone {
	case base.SkinToneLight:
		return core.RGB(0xFADCBF)
	case base.SkinToneMediumLight:
		return core.RGB(0xE0BB95)
	case base.SkinToneMedium:
		return core.RGB(0xBF8F68)
	case base.SkinToneMediumDark:
		return core.RGB(0x9B643D)
	case base.SkinToneDark:
		return core.RGB(0x594539)
	default:
		return core.RGB(0xFFD225)
	}
}

func isEmojiExtendRune(r rune) bool {
	return r == 0xFE0F || r == 0xFE0E || r == 0x20E3 ||
		(r >= 0x1F3FB && r <= 0x1F3FF) ||
		(r >= 0xE0020 && r <= 0xE007F) ||
		unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r)
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

// deleteLastDraftToken removes one emoji/grapheme cluster from the end of a
// composer draft (or a trailing ":shortcode:" token inserted by the inline
// custom emoji picker).
func deleteLastDraftToken(s string) string {
	if s == "" {
		return ""
	}
	// Strip a trailing ":shortcode:" (with optional trailing space).
	trimmed := strings.TrimSuffix(s, " ")
	if strings.HasSuffix(trimmed, ":") && len(trimmed) >= 3 {
		if open := strings.LastIndexByte(trimmed[:len(trimmed)-1], ':'); open >= 0 {
			inner := trimmed[open+1 : len(trimmed)-1]
			if inner != "" && !strings.ContainsAny(inner, " \t\n\r") {
				return trimmed[:open]
			}
		}
	}
	// Walk backward across one extended grapheme cluster (ZWJ chains, variation
	// selectors, Fitzpatrick skin tones, combining marks, and flag pairs).
	end := len(s)
	r, sz := utf8.DecodeLastRuneInString(s[:end])
	end -= sz
	if isRegionalIndicator(r) {
		if prev, psz := utf8.DecodeLastRuneInString(s[:end]); isRegionalIndicator(prev) {
			return s[:end-psz]
		}
		return s[:end]
	}
	for end > 0 {
		if isEmojiExtendRune(r) {
			r, sz = utf8.DecodeLastRuneInString(s[:end])
			end -= sz
			continue
		}
		prev, psz := utf8.DecodeLastRuneInString(s[:end])
		if prev == 0x200D { // ZWJ joins the preceding emoji into the same cluster
			end -= psz
			if end == 0 {
				break
			}
			r, sz = utf8.DecodeLastRuneInString(s[:end])
			end -= sz
			continue
		}
		break
	}
	return s[:end]
}
