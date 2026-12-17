// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func isStickerPackHidden(hidden []config.HiddenStickerPack, room id.RoomID, key string) bool {
	if room == "" {
		return false
	}
	return slices.Contains(hidden, config.HiddenStickerPack{RoomID: string(room), StateKey: key})
}

func (a *App) visiblePickerPacks(packs []state.CustomEmojiPack) []state.CustomEmojiPack {
	hidden := a.accountPrefs().Get().HiddenStickerPacks
	if len(hidden) == 0 {
		return packs
	}
	return slices.DeleteFunc(slices.Clone(packs), func(pack state.CustomEmojiPack) bool {
		return isStickerPackHidden(hidden, pack.RoomID, pack.StateKey)
	})
}

func equalPickerPacks(a, b []state.CustomEmojiPack) bool {
	return slices.EqualFunc(a, b, equalPickerPack)
}

func equalPickerPack(a, b state.CustomEmojiPack) bool {
	return a.ID == b.ID && a.Name == b.Name && a.AvatarMXC == b.AvatarMXC && a.RoomID == b.RoomID && a.StateKey == b.StateKey && a.RoomName == b.RoomName && slices.Equal(a.Emojis, b.Emojis)
}

func equalPickerRows(a, b []pickerGridRow) bool {
	return slices.EqualFunc(a, b, func(a, b pickerGridRow) bool {
		return a.key == b.key && a.packKey == b.packKey && a.header == b.header && equalPickerPack(a.pack, b.pack) && slices.Equal(a.items, b.items) && equalPickerPacks(a.itemPacks, b.itemPacks)
	})
}

func availableRecentImages(packs []state.CustomEmojiPack, recent []config.RecentCustomItem) []config.RecentCustomItem {
	var result []config.RecentCustomItem
	for _, rec := range recent {
		for _, pack := range packs {
			if string(pack.RoomID) != rec.PackRoom || pack.StateKey != rec.PackKey {
				continue
			}
			if slices.ContainsFunc(pack.Emojis, func(em state.CustomEmoji) bool { return string(em.URL) == rec.URL && em.Shortcode == rec.Shortcode }) {
				result = append(result, rec)
				break
			}
		}
	}
	return result
}

func (a *App) setStickerPackHidden(room id.RoomID, key string, hidden bool) {
	entry := config.HiddenStickerPack{RoomID: string(room), StateKey: key}
	a.accountPrefs().Save(func(p *config.AccountPreferences) {
		idx := slices.Index(p.HiddenStickerPacks, entry)
		if !hidden {
			if idx >= 0 {
				p.HiddenStickerPacks = slices.Delete(p.HiddenStickerPacks, idx, idx+1)
			}
			return
		}
		if idx < 0 {
			p.HiddenStickerPacks = append(p.HiddenStickerPacks, entry)
		}
	})
	a.NotifyStateChanged()
}
