// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

func TestReadableDocumentColors(t *testing.T) {
	// Catppuccin Mocha's base and text.
	bg, text := core.RGB(0x1e1e2e), core.RGB(0xcdd6f4)
	spans := func(html string) []textview.Span {
		doc := readableDocumentColors(rewriteDocumentLinks(textview.ParseHTML(html)), bg, text)
		var out []textview.Span
		var walk func([]textview.Inline)
		walk = func(in []textview.Inline) {
			for _, it := range in {
				switch v := it.(type) {
				case textview.Span:
					out = append(out, v)
					walk(v.Content)
				case textview.Spoiler:
					walk(v.Content)
				}
			}
		}
		walk(doc.Blocks[0].(textview.Paragraph).Content)
		return out
	}
	readable := func(name string, fg, on core.Color) {
		t.Helper()
		if r := theme.Contrast(fg, on); r < theme.MinTextContrast {
			t.Errorf("%s: %08x on %08x contrasts %.2f, want at least %v", name, fg, on, r, theme.MinTextContrast)
		}
	}

	if s := spans(`<font data-mx-color="#f38ba8">pink</font>`); s[0].Color != core.RGB(0xf38ba8) {
		t.Errorf("readable color changed to %08x", s[0].Color)
	}
	for _, hide := range []string{"#1e1e2e", "#000000", "#202030"} {
		s := spans(`<font data-mx-color="` + hide + `">x</font>`)
		readable(hide+" on the chat", s[0].Color, bg)
	}
	s := spans(`<font data-mx-color="#ffffff" data-mx-bg-color="#fefefe">x</font>`)
	readable("white on white", s[0].Color, core.RGB(0xfefefe))
	if s := spans(`<span data-mx-bg-color="#cdd6f4">x</span>`); s[0].Color == 0 {
		t.Error("a background the theme's text vanishes on keeps the text's color")
	} else {
		readable("theme text on its own color", s[0].Color, core.RGB(0xcdd6f4))
	}
	if s := spans(`<span data-mx-bg-color="#11111b">x</span>`); s[0].Color != 0 {
		t.Errorf("a dark background with readable theme text set the color to %08x", s[0].Color)
	}
	s = spans(`<span data-mx-bg-color="#000000"><font data-mx-color="#010101">x</font></span>`)
	readable("nested in an enclosing background", s[1].Color, core.RGB(0x000000))
	s = spans(`<span data-mx-spoiler><font data-mx-color="#1e1e2e">x</font></span>`)
	readable("inside a spoiler", s[1].Color, bg)
}
