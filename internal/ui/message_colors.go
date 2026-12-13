// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
)

// minTextContrast is the least contrast, as WCAG measures it, that text a
// message colors keeps against what is behind it: WCAG's floor for text
// of a message's size.
const minTextContrast = 4.5

// readableDocumentColors keeps the text a message colors readable: where a
// span's text would contrast less than minTextContrast with what is behind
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
				c := readableColor(spanFG, spanBG)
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

// readableColor returns fg, or fg moved toward white or black, whichever
// contrasts more with bg, just far enough to contrast minTextContrast
// with it.
func readableColor(fg, bg core.Color) core.Color {
	fg = fg.Over(bg)
	if contrastRatio(fg, bg) >= minTextContrast {
		return fg
	}
	toward := core.RGB(0xffffff)
	if contrastRatio(core.RGB(0x000000), bg) > contrastRatio(toward, bg) {
		toward = core.RGB(0x000000)
	}
	// The least mix that reaches the contrast, found by halving: 8 steps
	// land within half a percent of it.
	lo, hi := float32(0), float32(1)
	for range 8 {
		mid := (lo + hi) / 2
		if contrastRatio(nsui.Mix(fg, toward, mid), bg) >= minTextContrast {
			hi = mid
		} else {
			lo = mid
		}
	}
	return nsui.Mix(fg, toward, hi)
}
