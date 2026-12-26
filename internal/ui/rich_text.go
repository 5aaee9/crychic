// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"strings"

	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
)

// richTextPlugins returns the app-wide textview plugins for math formulas
// (TeX/Typst via Untie) and Mermaid diagrams (via limu). Provided once at the
// root scope via textview.Provide, every TextView in the app uses them.
func (a *App) richTextPlugins() []textview.Plugin {
	return []textview.Plugin{
		formula.Plugin(),
		{
			CodeLanguage: "mermaid",
			RenderCode: func(_ *core.Scope, code textview.CodeBlock) core.Node {
				return diagram.View{
					Source:     code.Code,
					FontSize:   a.chatTextPt(uiPt(14)),
					NoImages:   true,
					NoLinks:    true,
					ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
					ThemeFunc: func() *diagram.Theme {
						p := a.roles()
						return &diagram.Theme{
							Background: p.View,
							Text:       p.Text,
							Muted:      p.TextMuted,
							Line:       p.Border,
							Surface:    p.Card,
							SurfaceAlt: p.Fill,
							Border:     p.Border,
							Accent:     p.Accent,
							Critical:   p.Danger,
							Series: [8]core.Color{
								p.Accent, p.Success, p.Warning, p.Danger,
								p.Info, p.TextMuted, p.Identity[0], p.Identity[1],
							},
							Radius:      float32(uiPt(6)),
							StrokeWidth: 1,
						}
					},
				}
			},
		},
	}
}

// parseMatrixHTML parses Matrix formatted_body HTML into a textview.Document,
// translating Matrix MSC2191 display math (<div data-mx-maths="...">) into
// MathML with a TeX annotation so textview.ParseHTML produces a block Math
// node. Inline <span data-mx-maths="..."> is handled in matrixSpanInline.
func parseMatrixHTML(src string) textview.Document {
	if !strings.Contains(strings.ToLower(src), "data-mx-maths") {
		return textview.ParseHTML(src)
	}
	return textview.ParseHTML(rewriteMatrixDisplayMathHTML(src))
}

func rewriteMatrixDisplayMathHTML(src string) string {
	ctx := &html.Node{Type: html.ElementNode, DataAtom: atom.Body, Data: "body"}
	nodes, err := html.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return src
	}
	changed := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "div") {
			if tex, ok := htmlAttrValue(n, "data-mx-maths"); ok {
				if tex = strings.TrimSpace(tex); tex != "" {
					n.Data = "math"
					n.DataAtom = atom.Math
					n.Attr = []html.Attribute{{Key: "display", Val: "block"}}
					for c := n.FirstChild; c != nil; {
						next := c.NextSibling
						n.RemoveChild(c)
						c = next
					}
					ann := &html.Node{
						Type: html.ElementNode,
						Data: "annotation",
						Attr: []html.Attribute{{Key: "encoding", Val: "application/x-tex"}},
					}
					ann.AppendChild(&html.Node{Type: html.TextNode, Data: tex})
					n.AppendChild(ann)
					changed = true
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	if !changed {
		return src
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		if err := html.Render(&buf, n); err != nil {
			return src
		}
	}
	return buf.String()
}

func htmlAttrValue(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

// topicDocument parses a RoomTopic into a textview.Document using the same
// pipeline for both full room details and the single-line header subtitle:
// MSC3765 HTML when present, otherwise Markdown (with raw HTML disabled).
func topicDocument(topic matrix.RoomTopic, bg, fg core.Color) textview.Document {
	if strings.TrimSpace(topic.HTML) != "" {
		return readableDocumentColors(rewriteDocumentLinks(normalizeTopicDocument(parseMatrixHTML(topic.HTML))), bg, fg)
	}
	return rewriteDocumentLinks(normalizeTopicDocument(textview.ParseWith(topic.Plain, textview.Options{NoHTML: true})))
}

// inlinePreviewEmoji renders a compact custom emoji attachment inside a
// single-line preview (sidebar room list or header subtitle). Because it is a
// comparable value struct, nsgo keeps its mounted view and scope across
// updates until the emoji actually changes.
type inlinePreviewEmoji struct {
	app  *App
	mxc  id.ContentURIString
	alt  string
	edge core.Points
}

func (e inlinePreviewEmoji) Render(cx *core.Scope) core.Node {
	picture := e.app.trackMedia(cx, func() media.Ref {
		return media.Ref{MXC: e.mxc, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
	}, nil)
	iconSize := func() core.Points { return e.edge * 0.75 }
	placeholder := func(*core.Scope) core.Node {
		return core.Icon{
			SVG: lucide.Image(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: iconSize(), Color: e.app.roles().TextMuted}
			},
		}
	}
	return core.View{
		Label: e.alt,
		Style: core.Style{
			Width:          core.Pt(e.edge),
			Height:         core.Pt(e.edge),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			picture.View(mediaViewSpec{
				Fit:         core.Contain,
				Style:       fillBox,
				Failed:      e.app.mediaFailedIconFunc(iconSize),
				Placeholder: placeholder,
			}),
		},
	}
}

// flattenDocument collapses a multi-block textview.Document into a single
// textview.Paragraph so textview.TextView{MaxLines: N} renders every preview
// surface uniformly through nsgo's textview + nsgo-rich plugins.
func flattenDocument(doc textview.Document) textview.Document {
	var out []textview.Inline
	needSpace := false

	appendSpace := func() {
		if needSpace {
			out = append(out, textview.Text{Text: " "})
			needSpace = false
		}
	}

	var flattenInlines func([]textview.Inline) []textview.Inline
	flattenInlines = func(inlines []textview.Inline) []textview.Inline {
		var dst []textview.Inline
		for _, in := range inlines {
			switch v := in.(type) {
			case textview.Text:
				if fields := strings.Fields(v.Text); len(fields) > 0 {
					s := strings.Join(fields, " ")
					if needSpace {
						s = " " + s
					}
					dst = append(dst, textview.Text{Text: s})
					needSpace = true
				}
			case textview.Code:
				if fields := strings.Fields(v.Code); len(fields) > 0 {
					if needSpace {
						dst = append(dst, textview.Text{Text: " "})
					}
					dst = append(dst, textview.Code{Code: strings.Join(fields, " ")})
					needSpace = true
				}
			case textview.Keyboard:
				if fields := strings.Fields(v.Text); len(fields) > 0 {
					if needSpace {
						dst = append(dst, textview.Text{Text: " "})
					}
					dst = append(dst, textview.Keyboard{Text: strings.Join(fields, " ")})
					needSpace = true
				}
			case textview.Break:
				// Space inserted before the next token via needSpace.
			case textview.Math:
				if tex := strings.TrimSpace(v.TeX); tex != "" {
					if needSpace {
						dst = append(dst, textview.Text{Text: " "})
					}
					dst = append(dst, textview.Math{TeX: tex})
					needSpace = true
				}
			case textview.Image:
				if alt := strings.TrimSpace(emoticonAltText(v.Alt, v.Title)); alt != "" {
					if needSpace {
						dst = append(dst, textview.Text{Text: " "})
					}
					dst = append(dst, textview.Text{Text: alt})
					needSpace = true
				}
			case textview.Strong:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Strong{Content: sub})
				}
			case textview.Emphasis:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Emphasis{Content: sub})
				}
			case textview.Strikethrough:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Strikethrough{Content: sub})
				}
			case textview.Underline:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Underline{Content: sub})
				}
			case textview.Mark:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Mark{Color: v.Color, Content: sub})
				}
			case textview.Span:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Span{Color: v.Color, Background: v.Background, Content: sub})
				}
			case textview.Superscript:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Superscript{Content: sub})
				}
			case textview.Subscript:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Subscript{Content: sub})
				}
			case textview.Small:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Small{Content: sub})
				}
			case textview.Link:
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, sub...)
				}
			case textview.Spoiler:
				if needSpace {
					dst = append(dst, textview.Text{Text: " "})
					needSpace = false
				}
				if sub := flattenInlines(v.Content); len(sub) > 0 {
					dst = append(dst, textview.Spoiler{Reason: v.Reason, Content: sub})
				}
			case textview.Custom:
				if needSpace {
					dst = append(dst, textview.Text{Text: " "})
					needSpace = false
				}
				if len(v.Content) > 0 {
					if sub := flattenInlines(v.Content); len(sub) > 0 {
						v.Content = sub
						dst = append(dst, v)
					}
				} else {
					dst = append(dst, v)
					needSpace = true
				}
			}
		}
		return dst
	}

	var walkBlocks func([]textview.Block)
	walkBlocks = func(blocks []textview.Block) {
		for _, blk := range blocks {
			switch b := blk.(type) {
			case textview.Paragraph:
				out = append(out, flattenInlines(b.Content)...)
			case textview.Heading:
				if sub := flattenInlines(b.Content); len(sub) > 0 {
					out = append(out, textview.Strong{Content: sub})
				}
			case textview.Blockquote:
				walkBlocks(b.Children)
			case textview.List:
				for _, it := range b.Items {
					walkBlocks(it.Children)
				}
			case textview.CodeBlock:
				if fields := strings.Fields(b.Code); len(fields) > 0 {
					appendSpace()
					out = append(out, textview.Code{Code: strings.Join(fields, " ")})
					needSpace = true
				}
			case textview.Math:
				if tex := strings.TrimSpace(b.TeX); tex != "" {
					appendSpace()
					out = append(out, textview.Math{TeX: tex})
					needSpace = true
				}
			case textview.Table:
				for _, c := range b.Head {
					out = append(out, flattenInlines(c.Content)...)
				}
				for _, row := range b.Rows {
					for _, c := range row {
						out = append(out, flattenInlines(c.Content)...)
					}
				}
			case textview.Details:
				out = append(out, flattenInlines(b.Summary)...)
				walkBlocks(b.Children)
			case textview.Custom:
				if len(b.Content) > 0 {
					out = append(out, flattenInlines(b.Content)...)
				} else if len(b.Children) > 0 {
					walkBlocks(b.Children)
				} else if fields := strings.Fields(b.Text); len(fields) > 0 {
					appendSpace()
					out = append(out, textview.Text{Text: strings.Join(fields, " ")})
					needSpace = true
				}
			}
		}
	}

	walkBlocks(doc.Blocks)
	if len(out) == 0 {
		return textview.Document{}
	}
	return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: out}}}
}

// previewDocument builds a single-paragraph textview.Document for a
// MessagePreview, falling back to plain text when no formatted HTML is present.
func previewDocument(p state.MessagePreview, plain string, bg, fg core.Color) textview.Document {
	if p.Kind == state.PreviewText && strings.TrimSpace(p.FormattedBody) != "" {
		doc := flattenDocument(readableDocumentColors(rewriteDocumentLinks(parseMatrixHTML(p.FormattedBody)), bg, fg))
		if len(doc.Blocks) > 0 {
			return doc
		}
	}
	if plain == "" {
		return textview.Document{}
	}
	return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: []textview.Inline{textview.Text{Text: plain}}}}}
}

// prependInline prepends prefix to the first paragraph of doc.
func prependInline(doc textview.Document, prefix textview.Inline) textview.Document {
	if len(doc.Blocks) == 0 {
		return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: []textview.Inline{prefix}}}}
	}
	if p, ok := doc.Blocks[0].(textview.Paragraph); ok {
		inlines := make([]textview.Inline, 0, 1+len(p.Content))
		inlines = append(inlines, prefix)
		inlines = append(inlines, p.Content...)
		doc.Blocks[0] = textview.Paragraph{Content: inlines}
	}
	return doc
}

func (a *App) previewCustomSpan(c textview.Custom, emojiEdge core.Points) core.Span {
	switch c.Name {
	case "preview_sender":
		return core.Span{
			Content: c.Text,
			Style: core.Style{
				FontWeight: core.FontWeightSemibold,
				Color:      a.roles().Text,
			},
		}
	case "mx_emoticon":
		alt := c.Attributes["alt"]
		if alt == "" {
			alt = c.Text
		}
		src := c.Attributes["src"]
		if a != nil && emojiEdge > 0 && isMXCReactionKey(src) {
			return core.Span{
				Content: alt,
				Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
				Attachment: inlinePreviewEmoji{
					app:  a,
					mxc:  id.ContentURIString(src),
					alt:  alt,
					edge: emojiEdge,
				},
			}
		}
		return core.Span{Content: alt}
	case "mx_mention":
		label := strings.TrimSpace(c.Attributes["label"])
		if label == "" {
			label = c.Attributes["user_id"]
		}
		return core.Span{Content: label}
	case "mx_room":
		label := strings.TrimSpace(c.Attributes["label"])
		if label == "" {
			label = c.Attributes["target"]
		}
		return core.Span{Content: label}
	default:
		return core.Span{Content: c.Text}
	}
}

// previewTextView renders a flattened textview.Document on at most maxLines
// lines via nsgo's textview.TextView + provided nsgo-rich plugins, with
// PointerEventsNone so clicks pass through to the enclosing row.
func (a *App) previewTextView(
	docFunc func() textview.Document,
	maxLines int,
	rootStyle func() core.Style,
	emojiEdge core.Points,
) core.Node {
	return textview.TextView{
		DocumentFunc: docFunc,
		MaxLines:     maxLines,
		CustomSpan: func(c textview.Custom) core.Span {
			return a.previewCustomSpan(c, emojiEdge)
		},
		StyleOf: func(part textview.Part) core.Style {
			switch part {
			case textview.PartRoot:
				s := rootStyle()
				s.PointerEvents = core.PointerEventsNone
				return s
			case textview.PartStrong:
				return core.Style{FontWeight: core.FontWeightBold}
			case textview.PartEmphasis:
				return core.Style{FontStyle: core.FontStyleItalic}
			case textview.PartStrikethrough:
				return core.Style{TextDecoration: core.TextDecorationLineThrough}
			case textview.PartUnderline:
				return core.Style{TextDecoration: core.TextDecorationUnderline}
			case textview.PartCode, textview.PartKeyboard:
				return core.Style{FontFamily: a.effectiveMonoFontFamily()}
			case textview.PartMark:
				return core.Style{Background: a.roles().Selection}
			case textview.PartSpoiler:
				return core.Style{Background: a.roles().FillStrong, CornerRadius: uiPt(4)}
			default:
				return core.Style{}
			}
		},
	}
}
