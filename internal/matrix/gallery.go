// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func isGalleryType(msgType string) bool {
	return msgType == string(event.MsgUnstableGallery) || msgType == "m.gallery"
}

func formattedBody(content gjson.Result) string {
	if content.Get("format").Str == string(event.FormatHTML) {
		return content.Get("formatted_body").Str
	}
	return ""
}

func parseMedia(content gjson.Result) state.MediaItem {
	info := content.Get("info")
	item := state.MediaItem{
		Filename:  content.Get("filename").Str,
		MXC:       id.ContentURIString(content.Get("url").Str),
		File:      parseEncryptedFile(content.Get("file")),
		MIME:      info.Get("mimetype").Str,
		Width:     int(info.Get("w").Int()),
		Height:    int(info.Get("h").Int()),
		Size:      info.Get("size").Int(),
		Duration:  time.Duration(info.Get("duration").Int()) * time.Millisecond,
		ThumbMXC:  id.ContentURIString(info.Get("thumbnail_url").Str),
		ThumbFile: parseEncryptedFile(info.Get("thumbnail_file")),
		ThumbMIME: info.Get("thumbnail_info.mimetype").Str,
	}
	if item.File != nil && item.MXC == "" {
		item.MXC = item.File.URL
	}
	if item.ThumbFile != nil {
		item.ThumbMXC = item.ThumbFile.URL
	}
	if value := info.Get("is_animated"); value.IsBool() {
		animated := value.Bool()
		item.Animated = &animated
	}
	return item
}

func parseGalleryItem(content gjson.Result) (state.MediaItem, bool) {
	itemType := event.MessageType(content.Get("itemtype").Str)
	switch itemType {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
	default:
		return state.MediaItem{}, false
	}
	body := content.Get("body")
	if body.Type != gjson.String {
		return state.MediaItem{}, false
	}
	item := parseMedia(content)
	if !item.MXC.ParseOrIgnore().IsValid() || (item.File != nil && item.File.URL != item.MXC) {
		return state.MediaItem{}, false
	}
	if item.ThumbMXC != "" && !item.ThumbMXC.ParseOrIgnore().IsValid() {
		item.ThumbMXC, item.ThumbFile = "", nil
	}
	item.Type = itemType
	item.Body = body.Str
	item.FormattedBody = formattedBody(content)
	return item, true
}

// A forward copies the original JSON verbatim, including items we couldn't display.
func validForwardGallery(items gjson.Result) bool {
	if !items.IsArray() {
		return false
	}
	valid := false
	items.ForEach(func(_, content gjson.Result) bool {
		_, valid = parseGalleryItem(content)
		return valid
	})
	return valid
}

func applyMessageMedia(msg *state.Message, content gjson.Result) {
	msg.Gallery = nil
	var media state.MediaItem
	if isGalleryType(msg.MsgType) {
		if items := content.Get("itemtypes"); items.IsArray() {
			items.ForEach(func(_, content gjson.Result) bool {
				if item, ok := parseGalleryItem(content); ok {
					msg.Gallery = append(msg.Gallery, item)
				}
				return true
			})
		}
	} else {
		media = parseMedia(content)
	}
	msg.MediaMXC = media.MXC
	msg.MediaFile = media.File
	msg.MediaFilename = media.Filename
	msg.MediaMime = media.MIME
	msg.MediaWidth = media.Width
	msg.MediaHeight = media.Height
	msg.MediaSize = media.Size
	msg.MediaAnimated = media.Animated
	msg.MediaDuration = media.Duration
	msg.MediaThumbMXC = media.ThumbMXC
	msg.MediaThumbFile = media.ThumbFile
	msg.MediaThumbMime = media.ThumbMIME
}
