// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"
	"unicode"
	"unicode/utf8"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

const (
	ImagePackUsageSticker  = "sticker"
	ImagePackUsageEmoticon = "emoticon"
)

var (
	ErrImagePackShortcodeTaken   = errors.New("image pack shortcode already exists")
	ErrImagePackShortcodeInvalid = errors.New("invalid image pack shortcode")
	ErrImagePackNotImage         = errors.New("image pack media is not an image")
)

// validImagePackShortcode accepts Unicode shortcodes (including emoji) while
// rejecting characters that break :shortcode: parsing or HTML attributes.
func validImagePackShortcode(shortcode string) bool {
	if !utf8.ValidString(shortcode) {
		return false
	}
	count := utf8.RuneCountInString(shortcode)
	if count == 0 || count > 100 {
		return false
	}
	for _, r := range shortcode {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
		switch r {
		case ':', '`', '<', '>':
			return false
		}
	}
	return true
}

func normalizeImagePackUsages(usages []string) []string {
	var out []string
	for _, u := range usages {
		if u != ImagePackUsageSticker && u != ImagePackUsageEmoticon {
			continue
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	if len(out) == 0 {
		return []string{ImagePackUsageEmoticon}
	}
	return out
}

// DeleteRoomImagePack clears a room image pack slot with an empty images map.
func (s *Service) DeleteRoomImagePack(ctx context.Context, room id.RoomID, key string) error {
	if !s.CanImportImagePack(ctx, room) {
		return mautrix.MForbidden
	}
	_, err := s.client.Client.SendStateEvent(ctx, room, stateImagePack, key, map[string]any{"images": map[string]any{}})
	return err
}

func newImagePackEntry(shortcode string, url id.ContentURIString, usages []string, info map[string]any) (map[string]any, error) {
	if !validImagePackShortcode(shortcode) {
		return nil, ErrImagePackShortcodeInvalid
	}
	if !validPackMXC(url) {
		return nil, ErrImagePackInvalid
	}
	entry := map[string]any{"url": url, "body": shortcode, "usage": normalizeImagePackUsages(usages)}
	if len(info) > 0 {
		entry["info"] = info
	}
	return entry, nil
}
