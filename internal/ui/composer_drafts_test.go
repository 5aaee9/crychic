// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/mxrich"
)

func TestClipUTF8KeepsWholeCharacters(t *testing.T) {
	if got := clipUTF8("short", 8); got != "short" {
		t.Fatalf("clipUTF8 changed a short string: %q", got)
	}
	long := strings.Repeat("下", 400) // 3 bytes each
	got := clipUTF8(long, 1024)
	if len(got) > 1024 || !utf8.ValidString(got) || got != strings.Repeat("下", 341) {
		t.Fatalf("clipUTF8 = %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

func TestDraftPreviewDocumentUsesMatrixPipeline(t *testing.T) {
	bg, fg := core.RGB(0xFFFFFF), core.RGB(0x000000)

	// Literal punctuation in a Rich Text AST must not leak Markdown escapes.
	literalDoc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), "*literal* and [raw](url)", "")
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	if got := draftPreviewDocument(mxrich.RichDraft(literalDoc), bg, fg).PlainText(); got != "*literal* and [raw](url)" {
		t.Fatalf("literal RichDraft preview = %q, want %q", got, "*literal* and [raw](url)")
	}

	// Matrix-specific Markdown (<u>, mention pills) renders cleanly without raw HTML/URLs.
	richDoc, err := mxrich.DecodeMarkdown(mxrich.MessageSchema(), "<u>under</u> for [Alice](https://matrix.to/#/@alice:example.org)")
	if err != nil {
		t.Fatalf("DecodeMarkdown: %v", err)
	}
	if got := draftPreviewDocument(mxrich.RichDraft(richDoc), bg, fg).PlainText(); got != "under for Alice" {
		t.Fatalf("rich RichDraft preview = %q, want %q", got, "under for Alice")
	}
}
