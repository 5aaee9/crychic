// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxhtml

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
)

func TestParseMaths(t *testing.T) {
	doc := Parse(`<p>Area <span data-mx-maths="A = \pi r^2"><code>A = \pi r^2</code></span>.</p><div data-mx-maths="\int_0^1 x\,dx"><code>\int_0^1 x\,dx</code></div>`)
	if len(doc.Blocks) != 2 {
		t.Fatalf("blocks = %d, want 2: %#v", len(doc.Blocks), doc.Blocks)
	}
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block[0] = %T, want Paragraph", doc.Blocks[0])
	}
	var foundInline bool
	for _, in := range p.Content {
		if m, ok := in.(textview.Math); ok && !m.Display && m.TeX == `A = \pi r^2` {
			foundInline = true
		}
	}
	if !foundInline {
		t.Fatalf("inline math not found in %#v", p.Content)
	}
	bm, ok := doc.Blocks[1].(textview.Math)
	if !ok || bm.TeX != `\int_0^1 x\,dx` {
		t.Fatalf("block[1] = %#v, want block Math", doc.Blocks[1])
	}
}

func TestParseBlankMathKeepsFallback(t *testing.T) {
	doc := Parse(`<p><span data-mx-maths="   "><code>fallback</code></span></p>`)
	if got := doc.PlainText(); got != "fallback" {
		t.Fatalf("PlainText = %q, want %q", got, "fallback")
	}
}

func TestParseSpoilerMathPreservesSpoiler(t *testing.T) {
	doc := Parse(`<p><span data-mx-spoiler="hint" data-mx-maths="x^2">x^2</span></p>`)
	p := doc.Blocks[0].(textview.Paragraph)
	sp, ok := p.Content[0].(textview.Span)
	if !ok || sp.Attributes["data-mx-spoiler"] != "hint" {
		t.Fatalf("outer inline = %#v, want spoiler span", p.Content[0])
	}
	if len(sp.Content) != 1 {
		t.Fatalf("spoiler content = %#v, want 1 inline", sp.Content)
	}
	if m, ok := sp.Content[0].(textview.Math); !ok || m.TeX != "x^2" {
		t.Fatalf("spoiler inner = %#v, want Math{x^2}", sp.Content[0])
	}
}
