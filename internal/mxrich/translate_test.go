// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"strings"
	"testing"
)

func TestDraftPrepareTranslationRichAST(t *testing.T) {
	t.Parallel()
	s := MessageSchema()

	// 1. Literal Markdown punctuation in Rich Text AST must never be escaped or
	// re-parsed as Markdown when translated.
	litDoc, err := DecodeMatrix(s, `Hello *literal* <T> C:\path`, "")
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	litPrep := RichDraft(litDoc).PrepareTranslation()
	if len(litPrep.Segments()) != 1 || litPrep.Segments()[0] != `Hello *literal* <T> C:\path` {
		t.Fatalf("literal segments = %q", litPrep.Segments())
	}
	litRestored := litPrep.Restore([]string{`Bonjour *literal* <T> C:\path`})
	if !litRestored.IsRich() {
		t.Fatal("expected RichDraft after restoring RichDraft translation")
	}
	litEnc := litRestored.EncodeMatrix(EncodeOptions{})
	if litEnc.Format != "" || litEnc.Body != `Bonjour *literal* <T> C:\path` {
		t.Fatalf("restored literal rich draft encoded = %+v", litEnc)
	}

	// 2. Inline atoms (mention, resolved customEmote, mathInline) and inline code
	// stay in a single sentence segment and restore the exact original AST nodes
	// (including the resolved customEmote mxc:// URI and math TeX).
	const richHTML = `<p>Please tell <a href="https://matrix.to/#/@alice:example.org">Alice</a> to check <code>fmt.Println()</code>, <span data-mx-maths="E=mc^2"><code>E=mc^2</code></span> and <img data-mx-emoticon height="32" src="mxc://example.org/party" alt="Party" title="party"/></p>`
	atomDoc, err := DecodeMatrix(s, "fallback", richHTML)
	if err != nil {
		t.Fatalf("DecodeMatrix(atoms): %v", err)
	}
	atomPrep := RichDraft(atomDoc).PrepareTranslation()
	if len(atomPrep.Segments()) != 1 {
		t.Fatalf("expected 1 unified sentence segment for atoms+code, got %q", atomPrep.Segments())
	}
	masked := atomPrep.Segments()[0]
	for _, forbidden := range []string{"Alice", "@alice:example.org", "fmt.Println()", "E=mc^2", "party", "mxc://"} {
		if strings.Contains(masked, forbidden) {
			t.Fatalf("masked segment leaked %q: %q", forbidden, masked)
		}
	}
	// Simulate a provider lowercasing placeholder tokens while translating prose.
	translated := strings.Replace(masked, "Please tell", "请告诉", 1)
	translated = strings.Replace(translated, "to check", "查看", 1)
	translated = strings.Replace(translated, "and", "和", 1)
	translated = strings.ReplaceAll(translated, "CRYCHICTOKEN", "crychictoken")
	atomRestored := atomPrep.Restore([]string{translated})
	atomEnc := atomRestored.EncodeMatrix(EncodeOptions{})
	for _, want := range []string{
		"请告诉",
		"查看",
		`href="https://matrix.to/#/@alice:example.org">Alice</a>`,
		`<code>fmt.Println()</code>`,
		`data-mx-maths="E=mc^2"`,
		`src="mxc://example.org/party"`,
	} {
		if !strings.Contains(atomEnc.FormattedBody, want) {
			t.Fatalf("restored rich HTML missing %q:\n%s", want, atomEnc.FormattedBody)
		}
	}

	// 3. Formatted spans (bold, link) and non-translatable blocks (codeBlock, mathBlock)
	// preserve marks, surrounding spaces, and blocks even if MT trims whitespace.
	fmtDoc, err := DecodeMarkdown(s, "Hello **world** and [docs](https://example.org/docs)\n\n```go\nvar x = 1\n```\n\n$$\n\\frac{a}{b}\n$$")
	if err != nil {
		t.Fatalf("DecodeMarkdown(formatted): %v", err)
	}
	fmtPrep := RichDraft(fmtDoc).PrepareTranslation()
	if got := fmtPrep.Segments(); len(got) != 4 || got[0] != "Hello" || got[1] != "world" || got[2] != "and" || got[3] != "docs" {
		t.Fatalf("formatted rich segments = %q, want [Hello world and docs]", got)
	}
	fmtRestored := fmtPrep.Restore([]string{"你好", "世界", "和", "文档"})
	fmtEnc := fmtRestored.EncodeMatrix(EncodeOptions{})
	if !strings.Contains(fmtEnc.FormattedBody, "你好 <strong>世界</strong> 和 <a href=\"https://example.org/docs\">文档</a>") {
		t.Fatalf("restored formatted HTML = %q", fmtEnc.FormattedBody)
	}
	if !strings.Contains(fmtEnc.FormattedBody, "var x = 1") || !strings.Contains(fmtEnc.FormattedBody, `data-mx-maths="\frac{a}{b}"`) {
		t.Fatalf("codeBlock or mathBlock lost on restore: %q", fmtEnc.FormattedBody)
	}

	// 4. Leading // command-escape prefix is preserved on the first paragraph.
	slashDoc, err := DecodeMatrix(s, "// hello world", "")
	if err != nil {
		t.Fatalf("DecodeMatrix(slash): %v", err)
	}
	slashPrep := RichDraft(slashDoc).PrepareTranslation()
	if len(slashPrep.Segments()) != 1 || slashPrep.Segments()[0] != "hello world" {
		t.Fatalf("slash-escaped segments = %q", slashPrep.Segments())
	}
	slashRestored := slashPrep.Restore([]string{"bonjour monde"})
	if got := slashRestored.RawText(); got != "// bonjour monde" {
		t.Fatalf("restored slash-escaped raw = %q, want %q", got, "// bonjour monde")
	}

	// 5. Draft containing only non-translatable atoms has no segments.
	onlyDoc, err := DecodeMatrix(s, "", `<p><a href="https://matrix.to/#/@alice:example.org">Alice</a> <code>x()</code> <span data-mx-maths="x"><code>x</code></span></p>`)
	if err != nil {
		t.Fatalf("DecodeMatrix(only atoms): %v", err)
	}
	if RichDraft(onlyDoc).PrepareTranslation().HasTranslatableText() {
		t.Fatal("expected no translatable text for atoms-only rich draft")
	}
}

func TestDraftPrepareTranslationMarkdownGoldmark(t *testing.T) {
	t.Parallel()
	draft := "Ask @alice:example.org in #general:example.org about `fmt.Println()` :party_cat: $E=mc^2$ [Alice](https://matrix.to/#/@alice:example.org) and [docs](https://example.com/a?x=1) at 10:30:00"
	prep := MarkdownDraft(draft).PrepareTranslation()
	if !prep.HasTranslatableText() || len(prep.Segments()) != 1 {
		t.Fatalf("unexpected segments: %q", prep.Segments())
	}
	masked := prep.Segments()[0]
	for _, forbidden := range []string{
		"@alice:example.org",
		"#general:example.org",
		"`fmt.Println()`",
		":party_cat:",
		"$E=mc^2$",
		"Alice",
		"https://matrix.to/#/@alice:example.org",
		"https://example.com/a?x=1",
	} {
		if strings.Contains(masked, forbidden) {
			t.Fatalf("masked Markdown draft leaked %q: %q", forbidden, masked)
		}
	}
	if !strings.Contains(masked, "10:30:00") || !strings.Contains(masked, "[docs](") {
		t.Fatalf("timestamp or regular link label unexpectedly masked: %q", masked)
	}
	lowercased := strings.ReplaceAll(masked, "CRYCHICTOKEN", "crychictoken")
	if got := prep.Restore([]string{lowercased}).MarkdownText(); got != draft {
		t.Fatalf("restored = %q, want %q", got, draft)
	}

	// Regression cases that old hand-rolled ProtectDraft got wrong:
	// tilde fenced code blocks, indented code blocks, display math, and stray unclosed backtick.
	tricky := strings.Join([]string{
		"Hello `stray backtick",
		"~~~go",
		"var secret = @bob:example.org",
		"~~~",
		"",
		"    indentedCode()",
		"",
		"$$",
		"\\int_0^1 x\\,dx",
		"$$",
		"World",
	}, "\n")
	trickyPrep := MarkdownDraft(tricky).PrepareTranslation()
	if len(trickyPrep.Segments()) != 1 {
		t.Fatalf("tricky segments = %q", trickyPrep.Segments())
	}
	trickyMasked := trickyPrep.Segments()[0]
	for _, forbidden := range []string{"var secret", "indentedCode()", `\int_0^1`} {
		if strings.Contains(trickyMasked, forbidden) {
			t.Fatalf("tricky masked Markdown leaked %q:\n%s", forbidden, trickyMasked)
		}
	}
	if !strings.Contains(trickyMasked, "stray backtick") || !strings.Contains(trickyMasked, "World") {
		t.Fatalf("translatable prose around stray backtick/code was lost:\n%s", trickyMasked)
	}
	if got := trickyPrep.Restore([]string{trickyMasked}).MarkdownText(); got != tricky {
		t.Fatalf("tricky restore =\n%s\nwant:\n%s", got, tricky)
	}

	// Leading // command-escape prefix is preserved.
	slashPrep := MarkdownDraft("  // hello world").PrepareTranslation()
	if len(slashPrep.Segments()) != 1 || slashPrep.Segments()[0] != " hello world" {
		t.Fatalf("markdown slash segments = %q", slashPrep.Segments())
	}
	if got := slashPrep.Restore([]string{" bonjour monde"}).MarkdownText(); got != "  // bonjour monde" {
		t.Fatalf("restored markdown slash = %q", got)
	}

	// Tokens-only Markdown draft has no translatable text.
	onlyTokens := MarkdownDraft("!room:example.org @alice:example.org :wave: `code()` https://example.org [Alice](https://matrix.to/#/@alice:example.org) $x^2$")
	if onlyTokens.PrepareTranslation().HasTranslatableText() {
		t.Fatalf("expected no translatable text, got %q", onlyTokens.PrepareTranslation().Segments())
	}
}
