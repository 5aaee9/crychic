// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestPickerGridForGrowsThenAddsColumns(t *testing.T) {
	// The popover keeps its grid whatever its width.
	if g := pickerGridFor(false, 500, 72, 4, 4, 1); g != (pickerGrid{cols: 4, tile: 72}) {
		t.Fatalf("popover grid = %+v", g)
	}
	// Stickers: tiles grow until a fifth fits at 72, then never past five.
	if g := pickerGridFor(true, 360, 72, 4, 4, 1); g.cols != 4 || g.tile <= 72 {
		t.Fatalf("sticker grid at 360 = %+v, want 4 grown tiles", g)
	}
	if g := pickerGridFor(true, 400, 72, 4, 4, 1); g.cols != 5 {
		t.Fatalf("sticker grid at 400 = %+v, want 5 columns", g)
	}
	if g := pickerGridFor(true, 520, 72, 4, 4, 1); g.cols != 5 || g.tile <= 72 {
		t.Fatalf("sticker grid at 520 = %+v, want 5 grown tiles", g)
	}
	// Inline: at most three more columns than the popover's seven.
	if g := pickerGridFor(true, 520, 40, 2, 7, 3); g.cols != 10 {
		t.Fatalf("inline grid at 520 = %+v, want 10 columns", g)
	}
	// Narrower than the popover: the columns stay and the tiles shrink.
	if g := pickerGridFor(true, 240, 72, 4, 4, 1); g.cols != 4 || g.tile >= 72 {
		t.Fatalf("sticker grid at 240 = %+v, want 4 shrunk tiles", g)
	}
}

// The subscription test still passes the old column count; filtering is now width-independent.
func buildPickerGridRows(packs []state.CustomEmojiPack, recent []config.RecentCustomItem, query string, _ int, matchPackName bool) []pickerGridItem {
	return buildPickerGridItems(pickerGridSections(packs, recent, query, matchPackName))
}

func TestUnicodePickerGridItems(t *testing.T) {
	recent := []string{"\U0001f600", "mxc://example.org/custom", "\U0001f600", "\U0001f44b"}
	items := buildUnicodeEmojiItems(recent, "", nil)
	if headerIndexForUnicodeCategory(items, base.EmojiRecent) != 0 || headerIndexForUnicodeCategory(items, base.EmojiSmileys) != 3 {
		t.Fatal("expected two distinct recent tiles before the first Unicode category")
	}
	if items[1].emoji.Emoji != recent[0] || items[2].emoji.Emoji != recent[3] {
		t.Fatal("recent tiles lost their order")
	}
	people := 4 + len(base.EmojisInCategory(base.EmojiSmileys))
	if got := headerIndexForUnicodeCategory(items, base.EmojiPeople); got != people {
		t.Fatalf("people header at %d, want %d", got, people)
	}
	seen := make(map[string]bool, len(items))
	var category base.EmojiCategory
	for i, item := range items {
		if seen[item.key] || item.key == "" {
			t.Fatalf("item %d has missing or duplicate key %q", i, item.key)
		}
		seen[item.key] = true
		if item.isHeader {
			category = item.category
		} else if item.category != category || item.emoji.Emoji == "" {
			t.Fatalf("item %d is not a tile of category %d", i, category)
		}
	}
	found := buildUnicodeEmojiItems(recent, "  wave  ", []string{"en"})
	if len(found) == 0 {
		t.Fatal("expected Unicode search results")
	}
	for _, item := range found {
		if item.isHeader || item.category == base.EmojiRecent || !seen[item.key] {
			t.Fatalf("expected a catalog tile with its original key, got %q", item.key)
		}
	}
}

func TestPickerGridPackItems(t *testing.T) {
	wave := state.CustomEmoji{Shortcode: "wave", URL: "mxc://example.org/shared"}
	packs := []state.CustomEmojiPack{
		{ID: "cats", Name: "Cats", Emojis: []state.CustomEmoji{{Shortcode: "nap"}, wave}},
		{ID: "empty"},
		{ID: "dogs", Emojis: []state.CustomEmoji{wave}},
	}
	recent := []config.RecentCustomItem{
		{Shortcode: "wave", URL: string(wave.URL), PackRoom: "!room:example.org", PackKey: "dogs"},
		{Shortcode: "wave", URL: string(wave.URL), PackRoom: "!room:example.org", PackKey: "cats"},
	}
	items := buildPickerGridItems(pickerGridSections(packs, recent, "", true))
	if len(items) != 8 {
		t.Fatalf("got %d items, want 3 headers and 5 tiles", len(items))
	}
	for pack, want := range map[string]int{pickerRecentPackKey: 0, "cats": 3, "empty": -1, "dogs": 6} {
		if got := headerIndexForPack(items, pack); got != want {
			t.Errorf("header for %s at %d, want %d", pack, got, want)
		}
	}
	seen := make(map[string]bool)
	for i, item := range items {
		if seen[item.key] || item.key == "" {
			t.Fatalf("item %d has missing or duplicate key %q", i, item.key)
		}
		seen[item.key] = true
		if item.isHeader != (item.emoji == nil) {
			t.Fatalf("item %d has inconsistent header and tile data", i)
		}
	}
	for i, rec := range recent {
		item := items[i+1]
		if item.packKey != pickerRecentPackKey || item.pack.StateKey != rec.PackKey || *item.emoji != wave {
			t.Fatalf("recent tile %d lost its source pack", i)
		}
	}
	filtered := buildPickerGridItems(pickerGridSections(packs, recent, "cats :wave:", true))
	if len(filtered) != 2 || filtered[0].key != items[3].key || filtered[1].key != items[5].key {
		t.Fatal("search must retain only the matching header and tile with their original keys")
	}
}

func TestPickerGridColumnSpan(t *testing.T) {
	resetUIScale(t)
	setEffectiveUIScale(1)
	unicodeItems := buildUnicodeEmojiItems([]string{"\U0001f600", "\U0001f44b"}, "", nil)
	packs := []state.CustomEmojiPack{
		{ID: "cats", Emojis: []state.CustomEmoji{{Shortcode: "nap"}, {Shortcode: "wave"}}},
		{ID: "dogs", Emojis: []state.CustomEmoji{{Shortcode: "wave"}}},
	}
	packItems := buildPickerGridItems(pickerGridSections(packs, nil, "", true))
	isPackHeader := func(i int) bool { return packItems[i].isHeader }
	for _, test := range []struct {
		name        string
		base, gap   core.Points
		cols, extra int
		isHeader    func(int) bool
	}{
		{"unicode", 36, 2, 8, 4, func(i int) bool { return unicodeItems[i].isHeader }},
		{"inline", 40, 2, 7, 3, isPackHeader},
		{"sticker", 72, 4, 4, 1, isPackHeader},
	} {
		t.Run(test.name, func(t *testing.T) {
			var grid pickerGrid
			cells := pickerGridCells{
				columns:  func() int { return grid.cols },
				isHeader: test.isHeader,
			}
			for _, width := range []core.Points{300, 520, 300} {
				grid = pickerGridFor(true, width, test.base, test.gap, test.cols, test.extra)
				want := test.cols
				if width == 520 {
					want += test.extra
				}
				for index, span := range []int{want, 1, 1, want, 1} {
					if got := cells.columnSpan(index); got != span {
						t.Errorf("width %v: item %d spans %d, want %d", width, index, got, span)
					}
					if (cells.rowType(index) == "header") != (span == want) {
						t.Errorf("width %v: wrong cell type for item %d", width, index)
					}
				}
			}
		})
	}
}
