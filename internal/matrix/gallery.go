// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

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
	// The encrypted file is authoritative; some senders also leave a stray
	// plaintext url (NeoChat has sent its local file:// cache path).
	// compat(neochat)
	if item.File != nil {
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

func galleryItemType(kind event.MessageType) bool {
	switch kind {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
		return true
	}
	return false
}

func parseGalleryItem(content gjson.Result) (state.MediaItem, bool) {
	itemType := event.MessageType(content.Get("itemtype").Str)
	if !galleryItemType(itemType) {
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
	msg.IsVoice, msg.MediaWaveform = false, nil
	var media state.MediaItem
	if state.IsGalleryType(msg.MsgType) {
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
		if msg.MsgType == string(event.MsgAudio) {
			applyVoice(msg, &media, content)
		}
	}
	msg.SetMedia(media)
}

// applyVoice reads an audio message's MSC1767 audio block and whether
// MSC3245 marks it as a voice message.
func applyVoice(msg *state.Message, media *state.MediaItem, content gjson.Result) {
	msg.IsVoice = content.Get(gjson.Escape(msc.Voice.Unstable)).IsObject()
	audio := content.Get(gjson.Escape(msc.Audio.Unstable))
	if media.Duration <= 0 {
		media.Duration = max(time.Duration(audio.Get("duration").Int())*time.Millisecond, 0)
	}
	if points := audio.Get("waveform").Array(); len(points) > 0 {
		msg.MediaWaveform = make([]int, 0, min(len(points), maxWaveformPoints))
		for _, p := range points[:min(len(points), maxWaveformPoints)] {
			msg.MediaWaveform = append(msg.MediaWaveform, max(int(p.Int()), 0))
		}
	}
}

// maxWaveformPoints bounds what a sender's waveform may cost to keep and
// draw; senders use at most a few hundred.
const maxWaveformPoints = 512
