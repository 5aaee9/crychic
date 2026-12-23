// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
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

// maxShortcodeBytes is the longest shortcode the Matrix grammar allows.
const maxShortcodeBytes = 100

// ValidImagePackShortcode reports whether shortcode follows the Matrix
// shortcode grammar, which packs Crychic writes keep to: 1 to 100 ASCII
// letters, digits, "-" and "_".
func ValidImagePackShortcode(shortcode string) bool {
	if shortcode == "" || len(shortcode) > maxShortcodeBytes {
		return false
	}
	for i := range len(shortcode) {
		if !shortcodeByte(shortcode[i]) {
			return false
		}
	}
	return true
}

func shortcodeByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_'
}

// SuggestImagePackShortcode turns raw, such as a file name, into a valid
// shortcode: every run of other characters becomes one "_". It is "" when
// raw has no character the grammar allows.
func SuggestImagePackShortcode(raw string) string {
	var b strings.Builder
	sep := false
	for i := range len(raw) {
		if c := raw[i]; shortcodeByte(c) && c != '_' {
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteByte(c)
			sep = false
		} else {
			sep = true
		}
	}
	s := b.String()
	if len(s) > maxShortcodeBytes {
		s = strings.TrimRight(s[:maxShortcodeBytes], "_")
	}
	return s
}

// InvalidShortcodeError names a shortcode outside the Matrix grammar in a
// pack being imported.
type InvalidShortcodeError struct{ Shortcode string }

func (e *InvalidShortcodeError) Error() string {
	return "invalid image pack shortcode " + strconv.Quote(e.Shortcode)
}

func (e *InvalidShortcodeError) Is(target error) bool { return target == ErrImagePackShortcodeInvalid }

// exportableImagePackShortcode accepts the shortcodes of packs that predate
// the grammar, so they can still be backed up: any but those that break
// :shortcode: parsing or HTML attributes.
func exportableImagePackShortcode(shortcode string) bool {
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
	if !ValidImagePackShortcode(shortcode) {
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
