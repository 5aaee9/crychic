// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"

	"crychic/internal/mxhtml"
)

const (
	// PreviewSpoilerToken marks hidden spoiler content in preview text. The UI
	// replaces it with a localized label via ReplacePreviewTokens.
	PreviewSpoilerToken = "\uE003"
	previewEscapeToken  = "\uE004"

	previewSpoilerRune = '\uE003'
	previewEscapeRune  = '\uE004'
)

// PreviewPlainText returns text for one-line previews. It masks spoilers from
// formattedBody with PreviewSpoilerToken and quotes literal token characters
// in body. With an empty formattedBody it only normalizes tokens in body.
func PreviewPlainText(body, formattedBody string) string {
	if !hasPreviewSpoiler(formattedBody) {
		return escapePreviewToken(body)
	}
	doc := mxhtml.Parse(formattedBody)
	if !maskPreviewDocument(&doc) {
		return escapePreviewToken(body)
	}
	return doc.PlainText()
}

// ReplacePreviewTokens resolves PreviewPlainText's tokens for display:
// spoiler markers become label and quoted literal tokens become their
// original characters.
func ReplacePreviewTokens(text, label string) string {
	if !strings.Contains(text, PreviewSpoilerToken) && !strings.Contains(text, previewEscapeToken) {
		return text
	}
	var b strings.Builder
	quoted := false
	for _, r := range text {
		switch {
		case quoted:
			b.WriteRune(r)
			quoted = false
		case r == previewSpoilerRune:
			b.WriteString(label)
		case r == previewEscapeRune:
			quoted = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hasPreviewSpoiler reports whether formattedBody may carry a Matrix spoiler
// attribute. HTML attribute names are case-insensitive.
func hasPreviewSpoiler(formattedBody string) bool {
	return strings.Contains(strings.ToLower(formattedBody), "data-mx-spoiler")
}

func escapePreviewToken(s string) string {
	if !strings.Contains(s, PreviewSpoilerToken) && !strings.Contains(s, previewEscapeToken) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r == previewSpoilerRune || r == previewEscapeRune {
			b.WriteString(previewEscapeToken)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// maskPreviewDocument replaces spoiler content and quotes literal marker
// characters in the rest of the document, reporting whether it hid anything.
func maskPreviewDocument(doc *textview.Document) bool {
	masked := maskPreviewBlocks(doc.Blocks)
	for i := range doc.Footnotes {
		if maskPreviewBlocks(doc.Footnotes[i].Children) {
			masked = true
		}
	}
	return masked
}

func maskPreviewBlocks(blocks []textview.Block) bool {
	masked := false
	for i, blk := range blocks {
		switch b := blk.(type) {
		case textview.Paragraph:
			if maskPreviewInlines(b.Content) {
				masked = true
			}
			blocks[i] = b
		case textview.Heading:
			if maskPreviewInlines(b.Content) {
				masked = true
			}
			blocks[i] = b
		case textview.Blockquote:
			if maskPreviewBlocks(b.Children) {
				masked = true
			}
			blocks[i] = b
		case textview.List:
			for j := range b.Items {
				if maskPreviewBlocks(b.Items[j].Children) {
					masked = true
				}
			}
			blocks[i] = b
		case textview.Table:
			for j := range b.Head {
				if maskPreviewInlines(b.Head[j].Content) {
					masked = true
				}
			}
			for r := range b.Rows {
				for c := range b.Rows[r] {
					if maskPreviewInlines(b.Rows[r][c].Content) {
						masked = true
					}
				}
			}
			blocks[i] = b
		case textview.CodeBlock:
			b.Code = escapePreviewToken(b.Code)
			blocks[i] = b
		case textview.Math:
			b.TeX = escapePreviewToken(b.TeX)
			blocks[i] = b
		case textview.Details:
			if maskPreviewInlines(b.Summary) {
				masked = true
			}
			if maskPreviewBlocks(b.Children) {
				masked = true
			}
			blocks[i] = b
		case textview.Custom:
			b.Text = escapePreviewToken(b.Text)
			if maskPreviewInlines(b.Content) {
				masked = true
			}
			if maskPreviewBlocks(b.Children) {
				masked = true
			}
			blocks[i] = b
		}
	}
	return masked
}

func maskPreviewInlines(inlines []textview.Inline) bool {
	masked := false
	for i, in := range inlines {
		switch v := in.(type) {
		case textview.Text:
			v.Text = escapePreviewToken(v.Text)
			inlines[i] = v
		case textview.Code:
			v.Code = escapePreviewToken(v.Code)
			inlines[i] = v
		case textview.Keyboard:
			v.Text = escapePreviewToken(v.Text)
			inlines[i] = v
		case textview.Math:
			v.TeX = escapePreviewToken(v.TeX)
			inlines[i] = v
		case textview.Image:
			v.Alt = escapePreviewToken(v.Alt)
			v.Title = escapePreviewToken(v.Title)
			inlines[i] = v
		case textview.Strong:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Emphasis:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Strikethrough:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Underline:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Mark:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Span:
			if _, spoiler := v.Attributes["data-mx-spoiler"]; spoiler {
				inlines[i] = textview.Text{Text: PreviewSpoilerToken}
				masked = true
				continue
			}
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Spoiler:
			inlines[i] = textview.Text{Text: PreviewSpoilerToken}
			masked = true
		case textview.Superscript:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Subscript:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Small:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Link:
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			inlines[i] = v
		case textview.Custom:
			v.Text = escapePreviewToken(v.Text)
			if maskPreviewInlines(v.Content) {
				masked = true
			}
			if maskPreviewBlocks(v.Children) {
				masked = true
			}
			inlines[i] = v
		}
	}
	return masked
}
