// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"maunium.net/go/mautrix/event"

	"crychic/internal/mxhtml"
)

// unrenderableText reports whether a text, notice or emote message would
// show nothing: its HTML holds only what the timeline leaves out, such as an
// image from outside Matrix, or it has no HTML and a blank body. Other
// message types show their media or a placeholder of their own.
func unrenderableText(msgType, body, formattedBody string) bool {
	switch event.MessageType(msgType) {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		return false
	}
	if formattedBody != "" {
		return !blocksShow(mxhtml.Parse(formattedBody).Blocks)
	}
	return strings.TrimSpace(body) == ""
}

// blocksShow reports whether any of blocks shows something in a message
// row. Kinds it does not know count as showing, so a message is never
// hidden behind the placeholder by mistake.
func blocksShow(blocks []textview.Block) bool {
	for _, blk := range blocks {
		if blockShows(blk) {
			return true
		}
	}
	return false
}

func blockShows(blk textview.Block) bool {
	switch b := blk.(type) {
	case textview.Paragraph:
		return inlinesShow(b.Content)
	case textview.Heading:
		return inlinesShow(b.Content)
	case textview.Blockquote:
		return blocksShow(b.Children)
	case textview.List:
		return len(b.Items) > 0
	case textview.Table:
		for _, row := range append([][]textview.TableCell{b.Head}, b.Rows...) {
			for _, cell := range row {
				if inlinesShow(cell.Content) {
					return true
				}
			}
		}
		return false
	case textview.Math:
		return strings.TrimSpace(b.TeX) != ""
	}
	return true
}

func inlinesShow(inlines []textview.Inline) bool {
	for _, in := range inlines {
		if inlineShows(in) {
			return true
		}
	}
	return false
}

func inlineShows(in textview.Inline) bool {
	switch v := in.(type) {
	case textview.Text:
		return strings.TrimSpace(v.Text) != ""
	case textview.Break:
		return false
	case textview.Code:
		return strings.TrimSpace(v.Code) != ""
	case textview.Keyboard:
		return strings.TrimSpace(v.Text) != ""
	case textview.Math:
		return strings.TrimSpace(v.TeX) != ""
	case textview.Image:
		// The timeline shows mxc:// images and the text of any other one,
		// never the image itself (ui's imageInlines).
		return (strings.HasPrefix(v.Src, "mxc://") && len(v.Src) > len("mxc://")) ||
			strings.TrimSpace(v.Alt) != "" || strings.TrimSpace(v.Title) != ""
	case textview.Link:
		return strings.TrimSpace(v.URL) != "" || inlinesShow(v.Content)
	case textview.Strong:
		return inlinesShow(v.Content)
	case textview.Emphasis:
		return inlinesShow(v.Content)
	case textview.Strikethrough:
		return inlinesShow(v.Content)
	case textview.Underline:
		return inlinesShow(v.Content)
	case textview.Mark:
		return inlinesShow(v.Content)
	case textview.Span:
		return inlinesShow(v.Content)
	case textview.Spoiler:
		return inlinesShow(v.Content)
	case textview.Superscript:
		return inlinesShow(v.Content)
	case textview.Subscript:
		return inlinesShow(v.Content)
	case textview.Small:
		return inlinesShow(v.Content)
	}
	return true
}
