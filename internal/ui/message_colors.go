// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

// readableDocumentColors keeps the text a message colors readable: where a
// span's text would contrast less than theme.MinTextContrast with what is behind
// it (the span's own background, else an enclosing span's, else the chat's
// bg), its color moves toward white or black until it does, keeping its
// hue. A span that sets only a background checks the theme's text color
// on it the same way. Colors sent to hide text, in the chat's background
// or the span's, so show.
func readableDocumentColors(doc textview.Document, bg, text core.Color) textview.Document {
	return mapDocumentInlines(doc, func(inlines []textview.Inline) []textview.Inline {
		return readableInlineColors(inlines, bg, text)
	})
}

func readableInlineColors(inlines []textview.Inline, bg, fg core.Color) []textview.Inline {
	return mapInlineTree(inlines, func(in textview.Inline, _ func([]textview.Inline) []textview.Inline) []textview.Inline {
		switch v := in.(type) {
		case textview.Span:
			spanBG, spanFG := bg, fg
			if v.Background != 0 {
				spanBG = v.Background.Over(bg)
			}
			if v.Color != 0 {
				spanFG = v.Color
			}
			if v.Color != 0 || v.Background != 0 {
				c := theme.Readable(spanFG, spanBG, theme.MinTextContrast)
				if v.Color != 0 || c != spanFG {
					v.Color = c
				}
				spanFG = c
			}
			v.Content = readableInlineColors(v.Content, spanBG, spanFG)
			return []textview.Inline{v}
		case textview.Spoiler:
			v.Content = readableInlineColors(v.Content, bg, fg)
			return []textview.Inline{v}
		}
		return []textview.Inline{in}
	})
}
