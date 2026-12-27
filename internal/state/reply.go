// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// replySnippetMaxRunes caps a reply preview, which shows one line anyway.
const replySnippetMaxRunes = 140

// ReplySnippet flattens body into the one-line preview shown above a reply.
// A redacted message has none.
func ReplySnippet(body string, isRedacted bool) string {
	if isRedacted {
		return ""
	}
	clean := event.TrimReplyFallbackText(body)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	var nonEmpty []string
	for p := range strings.SplitSeq(clean, "\n") {
		if t := strings.TrimSpace(p); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	snippet := strings.Join(nonEmpty, " ")
	runes := []rune(snippet)
	if len(runes) > replySnippetMaxRunes {
		return string(runes[:replySnippetMaxRunes]) + "…"
	}
	return snippet
}

func IgnoredReply(eventID id.EventID, sender id.UserID) *ReplyRef {
	return &ReplyRef{EventID: eventID, Sender: sender, Resolved: true, IsIgnored: true}
}

// PreviewThumbFromLinkPreview returns an inline preview thumbnail for a
// social link preview when it carries an image.
func PreviewThumbFromLinkPreview(lp *LinkPreview) (PreviewThumb, bool) {
	if lp == nil || lp.ImageMXC == "" {
		return PreviewThumb{}, false
	}
	t := PreviewThumb{
		MXC:  lp.ImageMXC,
		File: lp.ImageFile,
		MIME: lp.ImageMime,
	}
	// Encrypted social preview images are already small thumbnails.
	if lp.ImageFile != nil {
		t.ThumbMXC = lp.ImageMXC
		t.ThumbFile = lp.ImageFile
		t.ThumbMIME = lp.ImageMime
	}
	return t, true
}

// PreviewThumbsFromMessage extracts up to MaxPreviewThumbs inline thumbnails
// for a message (sticker, gallery, image, video thumbnail, or link preview).
func PreviewThumbsFromMessage(m *Message) ([MaxPreviewThumbs]PreviewThumb, uint8) {
	var out [MaxPreviewThumbs]PreviewThumb
	if m == nil || m.IsIgnored || m.IsRedacted || m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable {
		return out, 0
	}
	var n uint8
	add := func(t PreviewThumb) {
		if int(n) < MaxPreviewThumbs && (t.MXC != "" || t.ThumbMXC != "") {
			out[n] = t
			n++
		}
	}
	switch {
	case m.IsSticker:
		if m.MediaMXC != "" {
			add(PreviewThumb{
				MXC:       m.MediaMXC,
				File:      m.MediaFile,
				MIME:      m.MediaMime,
				Size:      m.MediaSize,
				IsSticker: true,
			})
		}
	case IsGalleryType(m.MsgType):
		for _, item := range m.Gallery {
			if int(n) >= MaxPreviewThumbs {
				break
			}
			switch item.Type {
			case event.MsgImage:
				if item.MXC != "" || item.ThumbMXC != "" {
					add(PreviewThumb{
						MXC:       item.MXC,
						File:      item.File,
						MIME:      item.MIME,
						Size:      item.Size,
						ThumbMXC:  item.ThumbMXC,
						ThumbFile: item.ThumbFile,
						ThumbMIME: item.ThumbMIME,
					})
				}
			case event.MsgVideo:
				if item.ThumbMXC != "" {
					add(PreviewThumb{
						MXC:       item.ThumbMXC,
						File:      item.ThumbFile,
						MIME:      item.ThumbMIME,
						ThumbMXC:  item.ThumbMXC,
						ThumbFile: item.ThumbFile,
						ThumbMIME: item.ThumbMIME,
					})
				}
			}
		}
	case m.MsgType == string(event.MsgImage):
		if m.MediaMXC != "" || m.MediaThumbMXC != "" {
			add(PreviewThumb{
				MXC:       m.MediaMXC,
				File:      m.MediaFile,
				MIME:      m.MediaMime,
				Size:      m.MediaSize,
				ThumbMXC:  m.MediaThumbMXC,
				ThumbFile: m.MediaThumbFile,
				ThumbMIME: m.MediaThumbMime,
			})
		}
	case m.MsgType == string(event.MsgVideo):
		if m.MediaThumbMXC != "" {
			add(PreviewThumb{
				MXC:       m.MediaThumbMXC,
				File:      m.MediaThumbFile,
				MIME:      m.MediaThumbMime,
				ThumbMXC:  m.MediaThumbMXC,
				ThumbFile: m.MediaThumbFile,
				ThumbMIME: m.MediaThumbMime,
			})
		}
	default:
		if t, ok := PreviewThumbFromLinkPreview(m.LinkPreview); ok {
			add(t)
		}
	}
	return out, n
}

// ReplyRefFromMessage summarizes target as the message a reply points to.
func ReplyRefFromMessage(target *Message) *ReplyRef {
	if target.IsIgnored {
		return IgnoredReply(target.EventID, target.Sender)
	}
	plainSrc := PreviewPlainText(target.Body, target.FormattedBody)
	if plainSrc == "" && target.MediaFilename != "" && !target.IsRedacted {
		plainSrc = target.MediaFilename
	}
	snippet := ReplySnippet(plainSrc, target.IsRedacted)
	if target.Location != nil {
		snippet = PreviewPlainText(target.Location.Description, "")
	}
	unsupportedType := target.UnsupportedType
	if target.IsRedacted {
		unsupportedType = ""
	}
	unrenderable := target.Unrenderable && !target.IsRedacted
	formattedBody := ""
	if !target.IsRedacted && target.Location == nil && unsupportedType == "" && !unrenderable {
		formattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(target.FormattedBody))
	}
	thumbs, thumbCount := PreviewThumbsFromMessage(target)
	previewURL := ""
	if thumbCount == 0 && !target.IsRedacted && unsupportedType == "" && !unrenderable {
		previewURL = target.PreviewURL
	}
	return &ReplyRef{
		EventID:         target.EventID,
		Sender:          target.Sender,
		SenderName:      target.SenderName,
		SenderAbbr:      target.SenderAbbr,
		SenderAvatarMXC: target.SenderAvatarMXC,
		Snippet:         snippet,
		FormattedBody:   formattedBody,
		PreviewURL:      previewURL,
		Thumbs:          thumbs,
		ThumbCount:      thumbCount,
		MsgType:         target.MsgType,
		IsSticker:       target.IsSticker,
		IsRedacted:      target.IsRedacted,
		UnsupportedType: unsupportedType,
		Unrenderable:    unrenderable,
		ColorIndex:      target.SenderColorIdx,
		Resolved:        true,
	}
}
