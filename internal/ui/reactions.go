// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	customEmojiThumbMaxEdge = 64
	stickerThumbMaxEdge     = 160
	pickerRecentPackKey     = "__recent__"
	maxRecentStickers       = 8
	maxRecentInlineEmoji    = 7
	maxRecentReactions      = 9
)

var defaultQuickReactions = []string{"👍", "👎", "😄", "🎉", "😕", "❤️", "🚀", "👀", "🔥"}

func quickReactionFontSize(key string) core.Points {
	runes := []rune(key)
	if len(runes) <= 1 {
		return uiPt(16)
	}
	if len(runes) > 4 {
		return uiPt(11)
	}
	for _, r := range runes {
		if r < 0x80 {
			return uiPt(11)
		}
	}
	return uiPt(16)
}

func formatReactionKeyText(key string) string {
	if !strings.ContainsAny(key, "\r\n") {
		return key
	}
	r := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
	return r.Replace(key)
}

func messageHasOwnReaction(m *state.Message, key string) bool {
	if m == nil {
		return false
	}
	for _, r := range m.Reactions {
		if r.Key == key && r.Reacted {
			return true
		}
	}
	return false
}

func (a *App) customEmojiPacks(roomID id.RoomID) []state.CustomEmojiPack {
	if a.customEmojiPacksFn != nil {
		return a.customEmojiPacksFn(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.GetCustomEmojiPacks(context.Background(), roomID)
}

func (a *App) stickerPacks(roomID id.RoomID) []state.CustomEmojiPack {
	if a.stickerPacksFn != nil {
		return a.stickerPacksFn(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.GetStickerPacks(context.Background(), roomID)
}

type emojiPickerOptions struct {
	RoomID           func() id.RoomID
	AllowFreeform    bool
	AllowCustomPacks bool
	AllowStickers    bool
	// Docked fills the right sidebar or mobile panel and leaves the focus where it is.
	Docked bool
	// Width and Height override the default popover dimensions when > 0 and not Docked.
	Width, Height core.Points
	// OnDemandSearch hides the search field until the bottom bar's search
	// button is pressed, maximizing vertical grid space on mobile.
	OnDemandSearch bool
	// SearchOpen, when non-nil with OnDemandSearch, shares the search-open
	// signal with the enclosing mobile panel.
	SearchOpen *core.Signal[bool]
	// BottomBarY, when non-nil, returns an AnimatedNode translating the bottom
	// bar on the UI thread so it stays pinned while a mobile sheet expands.
	BottomBarY func() core.AnimatedNode
	// BottomBarSkirtHeight, when > 0 with BottomBarY, renders an opaque View
	// curtain below the translated bottom bar so list rows never peek beneath it.
	BottomBarSkirtHeight core.Points
	// BottomBarSafeInset, when non-nil, adds bottom padding inside the bottom
	// bar (for example SafeArea.Bottom when the mobile panel replaces the IME).
	BottomBarSafeInset func() core.Points
	OnSelect           func(key string)
	OnSelectCustom     func(pack state.CustomEmojiPack, em state.CustomEmoji)
	OnSelectSticker    func(pack state.CustomEmojiPack, em state.CustomEmoji)
	OnBackspace        func()
	OnCancel           func()
}

type pickerGridItem struct {
	key      string
	packKey  string
	isHeader bool
	pack     *state.CustomEmojiPack
	emoji    *state.CustomEmoji
}

type pickerPackSection struct {
	key       string
	packKey   string
	header    string
	pack      state.CustomEmojiPack
	items     []state.CustomEmoji
	itemPacks []state.CustomEmojiPack
}

// The subscription comparator operates on whole packs, independent of the grid width.
type pickerGridRow = pickerPackSection

func pickerPackKey(pack state.CustomEmojiPack) string {
	if pack.ID != "" {
		return pack.ID
	}
	if pack.RoomID != "" || pack.StateKey != "" {
		return string(pack.RoomID) + ":" + pack.StateKey
	}
	return pack.Name
}

func pickerPackIconURL(pack state.CustomEmojiPack) id.ContentURIString {
	if pack.AvatarMXC != "" {
		return pack.AvatarMXC
	}
	for _, em := range pack.Emojis {
		if em.URL != "" {
			return em.URL
		}
	}
	return ""
}

func pickerQueryTokens(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.Trim(f, ":")
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func pickerItemMatchesTokens(packName string, em state.CustomEmoji, tokens []string, matchPackName bool) bool {
	if len(tokens) == 0 {
		return true
	}
	sc := strings.ToLower(em.Shortcode)
	body := strings.ToLower(em.Body)
	pn := ""
	if matchPackName {
		pn = strings.ToLower(packName)
	}
	for _, tok := range tokens {
		if !strings.Contains(sc, tok) && !strings.Contains(body, tok) && (!matchPackName || !strings.Contains(pn, tok)) {
			return false
		}
	}
	return true
}

func pickerGridSections(packs []state.CustomEmojiPack, recent []config.RecentCustomItem, query string, matchPackName bool) []pickerPackSection {
	tokens := pickerQueryTokens(query)
	sections := make([]pickerPackSection, 0, len(packs)+1)
	if len(tokens) == 0 && len(recent) > 0 {
		section := pickerPackSection{
			key:       "hdr:recent",
			packKey:   pickerRecentPackKey,
			items:     make([]state.CustomEmoji, len(recent)),
			itemPacks: make([]state.CustomEmojiPack, len(recent)),
		}
		for i, rec := range recent {
			section.items[i] = recentItemToCustomEmoji(rec)
			section.itemPacks[i] = recentItemToPack(rec)
		}
		sections = append(sections, section)
	}
	for _, pack := range packs {
		matched := pack.Emojis
		if len(tokens) != 0 {
			matched = nil
			for _, em := range pack.Emojis {
				if pickerItemMatchesTokens(pack.Name, em, tokens, matchPackName) {
					matched = append(matched, em)
				}
			}
		}
		if len(matched) != 0 {
			pk := pickerPackKey(pack)
			sections = append(sections, pickerPackSection{
				key: "hdr:pack:" + pk, packKey: pk, header: pack.Name, pack: pack, items: matched,
			})
		}
	}
	return sections
}

func buildPickerGridItems(sections []pickerPackSection) []pickerGridItem {
	count := len(sections)
	for i := range sections {
		count += len(sections[i].items)
	}
	items := make([]pickerGridItem, 0, count)
	for i := range sections {
		section := &sections[i]
		items = append(items, pickerGridItem{key: section.key, packKey: section.packKey, isHeader: true, pack: &section.pack})
		for j := range section.items {
			pack, em := &section.pack, &section.items[j]
			if section.itemPacks != nil {
				pack = &section.itemPacks[j]
			}
			key := fmt.Sprintf("tile:%q:%q:%q:%q", section.packKey, pickerPackKey(*pack), em.Shortcode, em.URL)
			items = append(items, pickerGridItem{key: key, packKey: section.packKey, pack: pack, emoji: em})
		}
	}
	return items
}

func headerIndexForPack(items []pickerGridItem, packKey string) int {
	for i := range items {
		if items[i].isHeader && items[i].packKey == packKey {
			return i
		}
	}
	return -1
}

func recentItemToCustomEmoji(r config.RecentCustomItem) state.CustomEmoji {
	return state.CustomEmoji{
		Shortcode: r.Shortcode,
		Body:      r.Body,
		URL:       id.ContentURIString(r.URL),
		MIME:      r.MIME,
		Width:     r.Width,
		Height:    r.Height,
		Size:      r.Size,
		ImageInfo: r.ImageInfo,
	}
}

func recentItemToPack(r config.RecentCustomItem) state.CustomEmojiPack {
	return state.CustomEmojiPack{
		Name:     r.PackName,
		RoomID:   id.RoomID(r.PackRoom),
		StateKey: r.PackKey,
	}
}

func upsertRecentCustomItem(list []config.RecentCustomItem, item config.RecentCustomItem, limit int) []config.RecentCustomItem {
	if limit <= 0 || (item.URL == "" && item.Shortcode == "") {
		return list
	}
	out := make([]config.RecentCustomItem, 0, min(len(list)+1, limit))
	out = append(out, item)
	for _, existing := range list {
		if len(out) >= limit {
			break
		}
		same := existing.PackRoom == item.PackRoom && existing.PackKey == item.PackKey && ((item.URL != "" && existing.URL == item.URL) ||
			(item.URL == "" && existing.Shortcode == item.Shortcode))
		if same {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func (a *App) recordRecentSticker(pack state.CustomEmojiPack, em state.CustomEmoji) {
	item := config.RecentCustomItem{
		Shortcode: em.Shortcode,
		Body:      em.Body,
		URL:       string(em.URL),
		MIME:      em.MIME,
		Width:     em.Width,
		Height:    em.Height,
		Size:      em.Size,
		PackRoom:  string(pack.RoomID),
		PackKey:   pack.StateKey,
		PackName:  pack.Name,
		ImageInfo: em.ImageInfo,
	}
	a.accountPrefs().Save(func(p *config.AccountPreferences) {
		p.RecentStickers = upsertRecentCustomItem(p.RecentStickers, item, maxRecentStickers)
	})
}

// isRegularReactionKey reports whether key is a regular reaction rather than
// a freeform reaction. Regular reactions are custom mxc:// emoji or Unicode
// emoji.
func isRegularReactionKey(key string) bool {
	if isMXCReactionKey(key) {
		return true
	}
	if slices.ContainsFunc([]rune(key), func(r rune) bool { return r >= 0x2000 }) {
		_, ok := base.EmojiByString(key)
		return ok
	}
	return false
}

func upsertRecentReaction(list []string, key string, limit int) []string {
	key = strings.TrimSpace(key)
	if limit <= 0 || !isRegularReactionKey(key) {
		return list
	}
	out := make([]string, 0, min(len(list)+1, limit))
	out = append(out, key)
	for _, existing := range list {
		if len(out) >= limit {
			break
		}
		if existing == "" || existing == key {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func (a *App) recordRecentReaction(key string) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.RecentReactions = upsertRecentReaction(p.RecentReactions, key, maxRecentReactions)
	})
}

func (a *App) quickReactionKeys() []string {
	var recent []string
	if a.recentReactions != nil {
		recent = a.recentReactions.Get()
	} else {
		recent = a.accountPrefs().Get().RecentReactions
	}
	out := make([]string, 0, maxRecentReactions)
	seen := make(map[string]struct{}, maxRecentReactions)
	add := func(k string) {
		if k == "" || len(out) >= maxRecentReactions {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	for _, k := range recent {
		add(k)
	}
	for _, k := range a.syncedRecentEmoji() {
		if _, ok := base.EmojiByString(k); ok {
			add(k)
		}
	}
	for _, k := range defaultQuickReactions {
		add(k)
	}
	return out
}

// syncedRecentEmoji returns the account's recent emoji, which may include
// values the picker does not recognise. Callers read it once so remote
// updates do not reshuffle an open picker or menu.
func (a *App) syncedRecentEmoji() []string {
	if a.store == nil {
		return nil
	}
	var out []string
	a.store.WithRLock(func(st *state.Store) { out = slices.Clone(st.Account.RecentEmoji) })
	return out
}

// recordEmojiUse records the emoji in keys, in order, in the account's recent
// emoji. Keys that are not emoji (custom or freeform reactions) are ignored.
func (a *App) recordEmojiUse(keys ...string) {
	if a.matrix == nil {
		return
	}
	var uses []string
	for _, k := range keys {
		if em, ok := base.EmojiByString(k); ok {
			uses = append(uses, em.Emoji)
		}
	}
	a.matrix.RecordEmojiUse(uses...)
}

func sentTextEmojis(text string, formatted bool, packs []state.CustomEmojiPack) []string {
	if formatted && strings.Contains(text, ":") {
		text = matrix.ExpandDefaultEmojiShortcodes(text, packs)
	}
	return emojisInText(text)
}

func recordSentRichTextEmoji(svc *matrix.Service, roomID id.RoomID, doc *richeditor.Node, text string, formatted bool) {
	if svc == nil {
		return
	}
	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(text, ":") {
		packs = svc.GetCustomEmojiPacks(context.Background(), roomID)
	}
	if doc != nil {
		body := matrix.BuildRichTextContent(doc, formatted, packs, nil).Body
		svc.RecordEmojiUse(emojisInText(body)...)
		return
	}
	svc.RecordEmojiUse(sentTextEmojis(text, formatted, packs)...)
}

// maxEmojiRunes bounds the longest emoji sequence (ZWJ with skin tones).
const maxEmojiRunes = 12

// emojisInText returns the emoji in text in order of appearance, matching the
// longest known sequence at each position.
func emojisInText(text string) []string {
	runes := []rune(text)
	var out []string
	for i := 0; i < len(runes); {
		step := 1
		for l := min(maxEmojiRunes, len(runes)-i); l > 0; l-- {
			cand := runes[i : i+l]
			// Plain ASCII and Latin-1 text such as digits or "©" also matches
			// emoji table entries; only count sequences with an emoji code point
			// or presentation selector.
			if !slices.ContainsFunc(cand, func(r rune) bool { return r >= 0x2000 }) {
				continue
			}
			if em, ok := base.EmojiByString(string(cand)); ok {
				out = append(out, em.Emoji)
				step = l
				break
			}
		}
		i += step
	}
	return out
}

func (a *App) recordRecentInlineEmoji(pack state.CustomEmojiPack, em state.CustomEmoji) {
	item := config.RecentCustomItem{
		Shortcode: em.Shortcode,
		Body:      em.Body,
		URL:       string(em.URL),
		MIME:      em.MIME,
		Width:     em.Width,
		Height:    em.Height,
		Size:      em.Size,
		PackRoom:  string(pack.RoomID),
		PackKey:   pack.StateKey,
		PackName:  pack.Name,
		ImageInfo: em.ImageInfo,
	}
	a.accountPrefs().Save(func(p *config.AccountPreferences) {
		p.RecentInlineEmoji = upsertRecentCustomItem(p.RecentInlineEmoji, item, maxRecentInlineEmoji)
	})
}

func emojiCategoryName(c base.EmojiCategory) string {
	switch c {
	case base.EmojiRecent:
		return "recent"
	case base.EmojiPeople:
		return "people"
	case base.EmojiAnimals:
		return "animals"
	case base.EmojiFood:
		return "food"
	case base.EmojiTravel:
		return "travel"
	case base.EmojiActivities:
		return "activities"
	case base.EmojiObjects:
		return "objects"
	case base.EmojiSymbols:
		return "symbols"
	case base.EmojiFlags:
		return "flags"
	default:
		return "smileys"
	}
}

func parseEmojiCategory(s string) base.EmojiCategory {
	switch s {
	case "recent":
		return base.EmojiRecent
	case "people":
		return base.EmojiPeople
	case "animals":
		return base.EmojiAnimals
	case "food":
		return base.EmojiFood
	case "travel":
		return base.EmojiTravel
	case "activities":
		return base.EmojiActivities
	case "objects":
		return base.EmojiObjects
	case "symbols":
		return base.EmojiSymbols
	case "flags":
		return base.EmojiFlags
	default:
		return base.EmojiSmileys
	}
}
