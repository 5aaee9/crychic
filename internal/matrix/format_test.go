// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestBuildTextContent(t *testing.T) {
	t.Parallel()
	// Formatted Markdown produces org.matrix.custom.html + raw body.
	md := BuildTextContentFull("**bold** and `code`", true, nil, nil)
	if md.MsgType != event.MsgText {
		t.Fatalf("MsgType = %q, want %q", md.MsgType, event.MsgText)
	}
	if md.Body != "**bold** and `code`" {
		t.Fatalf("Body = %q", md.Body)
	}
	if md.Format != event.FormatHTML {
		t.Fatalf("Format = %q, want %q", md.Format, event.FormatHTML)
	}
	if !strings.Contains(md.FormattedBody, "<strong>bold</strong>") || !strings.Contains(md.FormattedBody, "<code>code</code>") {
		t.Fatalf("unexpected FormattedBody = %q", md.FormattedBody)
	}

	// Send without format (Ctrl+Enter) sends raw plain text only.
	raw := BuildTextContentFull("**bold** and `code`", false, nil, nil)
	if raw.Format != "" || raw.FormattedBody != "" {
		t.Fatalf("expected unformatted payload when formatted=false, got Format=%q FormattedBody=%q", raw.Format, raw.FormattedBody)
	}
	if raw.Body != "**bold** and `code`" {
		t.Fatalf("Body = %q", raw.Body)
	}

	// Plain text without Markdown syntax stays unformatted even when formatted=true.
	plain := BuildTextContentFull("hello world", true, nil, nil)
	if plain.Format != "" || plain.FormattedBody != "" {
		t.Fatalf("expected plain text to stay unformatted, got Format=%q FormattedBody=%q", plain.Format, plain.FormattedBody)
	}

	// Raw HTML in user input is not interpreted (allowHTML=false).
	htmlIn := BuildTextContentFull("<script>alert(1)</script>", true, nil, nil)
	if strings.Contains(htmlIn.FormattedBody, "<script>") {
		t.Fatalf("raw HTML should not pass through unescaped: %q", htmlIn.FormattedBody)
	}

	// Inline and display TeX math expand to MSC2191 data-mx-maths HTML while
	// keeping original TeX in Body and leaving currency / code spans untouched.
	inlineMath := BuildTextContentFull("Energy $E = m_0 c^2$ here", true, nil, nil)
	if inlineMath.Body != "Energy $E = m_0 c^2$ here" {
		t.Fatalf("inline math Body = %q", inlineMath.Body)
	}
	if !strings.Contains(inlineMath.FormattedBody, `<span data-mx-maths="E = m_0 c^2"><code>E = m_0 c^2</code></span>`) {
		t.Fatalf("inline math FormattedBody = %q", inlineMath.FormattedBody)
	}

	displayMath := BuildTextContentFull("$$\n\\int_0^1 x\\,dx\n$$", true, nil, nil)
	if !strings.Contains(displayMath.FormattedBody, `<div data-mx-maths="\int_0^1 x\,dx"><code>\int_0^1 x\,dx</code></div>`) {
		t.Fatalf("display math FormattedBody = %q", displayMath.FormattedBody)
	}

	currency := BuildTextContentFull("Costs $5 to $10", true, nil, nil)
	if currency.Format != "" || strings.Contains(currency.FormattedBody, "data-mx-maths") {
		t.Fatalf("currency should not trigger math: Format=%q FormattedBody=%q", currency.Format, currency.FormattedBody)
	}

	codeMath := BuildTextContentFull("Use `$x^2$` literally", true, nil, nil)
	if strings.Contains(codeMath.FormattedBody, "data-mx-maths") {
		t.Fatalf("code span should not trigger math: %q", codeMath.FormattedBody)
	}
}
