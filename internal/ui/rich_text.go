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

// inlinePreviewEmoji renders a compact custom emoji attachment inside a
// single-line preview (sidebar room list or header subtitle). Because it is a
// comparable value struct, nsgo keeps its mounted view and scope across
// SpansFunc re-evaluations until the emoji actually changes.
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

// inlinePreviewFormula renders an inline formula attachment inside a
// single-line preview. Because it is a comparable value struct (unlike
// formula.View, which holds func and slice fields), nsgo keeps its mounted
// view and scope across SpansFunc re-evaluations until the formula changes.
type inlinePreviewFormula struct {
	source string
}

func (f inlinePreviewFormula) Render(*core.Scope) core.Node {
	return formula.View{Source: f.source}
}

// inlinePreviewSpoilerAttachment obscures an inline attachment inside a
// single-line preview spoiler bar without leaking its content.
type inlinePreviewSpoilerAttachment struct {
	inner  core.Node
	bg     core.Color
	radius core.Points
}

func (s inlinePreviewSpoilerAttachment) Render(*core.Scope) core.Node {
	return core.View{
		Style: core.Style{
			Background:   s.bg,
			CornerRadius: s.radius,
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Opacity: core.Alpha(0), PointerEvents: core.PointerEventsNone},
				Children: []core.Node{s.inner},
			},
		},
	}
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

// singleLineRichSpans renders Matrix HTML into uniform single-line core.Spans
// for MaxLines: 1 surfaces (sidebar room list preview, room header subtitle,
// etc.), reusing the standard parseMatrixHTML -> rewriteDocumentLinks ->
// readableDocumentColors pipeline so bold, italic, strikethrough, underline,
// inline code, colors, spoilers, inline math, and custom emoticons render
// consistently everywhere.
func (a *App) singleLineRichSpans(htmlBody string, bg, fg core.Color, baseStyle core.Style, emojiEdge core.Points) []core.Span {
	if strings.TrimSpace(htmlBody) == "" {
		return nil
	}
	doc := readableDocumentColors(rewriteDocumentLinks(parseMatrixHTML(htmlBody)), bg, fg)
	return a.singleLineDocSpans(doc, baseStyle, emojiEdge)
}

// singleLineDocSpans flattens a parsed textview.Document into single-line
// core.Spans for MaxLines: 1 surfaces.
func (a *App) singleLineDocSpans(doc textview.Document, baseStyle core.Style, emojiEdge core.Points) []core.Span {
	monoFont := core.FontMonospace
	spoilerBar := core.CurrentColor
	if a != nil {
		monoFont = a.effectiveMonoFontFamily()
		if a.prefs != nil || a.store != nil {
			spoilerBar = a.roles().FillStrong
		}
	}

	var spans []core.Span
	needSpace := false

	appendText := func(s string, st core.Style) {
		fields := strings.Fields(s)
		if len(fields) == 0 {
			return
		}
		var b strings.Builder
		for _, f := range fields {
			if needSpace {
				b.WriteByte(' ')
			}
			b.WriteString(f)
			needSpace = true
		}
		spans = append(spans, core.Span{Content: b.String(), Style: st})
	}
	appendAttachment := func(content string, st core.Style, att core.Node) {
		if needSpace {
			spans = append(spans, core.Span{Content: " ", Style: baseStyle})
		}
		spans = append(spans, core.Span{Content: content, Style: st, Attachment: att})
		needSpace = true
	}

	var walkInlines func([]textview.Inline, core.Style)
	walkInlines = func(inlines []textview.Inline, st core.Style) {
		for _, in := range inlines {
			switch v := in.(type) {
			case textview.Text:
				appendText(v.Text, st)
			case textview.Code:
				appendText(v.Code, st.Merge(core.Style{FontFamily: monoFont}))
			case textview.Keyboard:
				appendText(v.Text, st.Merge(core.Style{FontFamily: monoFont}))
			case textview.Math:
				if tex := strings.TrimSpace(v.TeX); tex != "" {
					appendAttachment("$"+tex+"$", st, inlinePreviewFormula{source: tex})
				}
			case textview.Break:
				// Space inserted before the next token via needSpace.
			case textview.Spoiler:
				if needSpace {
					spans = append(spans, core.Span{Content: " ", Style: baseStyle})
					needSpace = false
				}
				from := len(spans)
				walkInlines(v.Content, st)
				radius := uiPt(4)
				for i := from; i < len(spans); i++ {
					sp := &spans[i]
					if sp.Attachment != nil {
						sp.Attachment = inlinePreviewSpoilerAttachment{
							inner:  sp.Attachment,
							bg:     spoilerBar,
							radius: radius,
						}
						continue
					}
					sp.Style.TextDecoration = core.TextDecorationNone
					sp.Style.TextDecorationColor = 0
					sp.Style.CornerRadius = radius
					sp.Style.Background = spoilerBar
					if spoilerBar != core.CurrentColor {
						sp.Style.Color = core.SetColor(spoilerBar.Faded(0))
					} else {
						sp.Style.Color = 0
					}
				}
			case textview.Strong:
				walkInlines(v.Content, st.Merge(core.Style{FontWeight: core.FontWeightBold}))
			case textview.Emphasis:
				walkInlines(v.Content, st.Merge(core.Style{FontStyle: core.FontStyleItalic}))
			case textview.Strikethrough:
				walkInlines(v.Content, st.Merge(core.Style{TextDecoration: core.TextDecorationLineThrough}))
			case textview.Underline:
				walkInlines(v.Content, st.Merge(core.Style{TextDecoration: core.TextDecorationUnderline}))
			case textview.Mark:
				next := st
				if v.Color != 0 {
					next = next.Merge(core.Style{Background: v.Color})
				}
				walkInlines(v.Content, next)
			case textview.Span:
				next := st
				if v.Color != 0 {
					next.Color = v.Color
				}
				if v.Background != 0 {
					next.Background = v.Background
				}
				walkInlines(v.Content, next)
			case textview.Superscript:
				walkInlines(v.Content, st.Merge(core.Style{VerticalAlign: core.VerticalAlignSuper}))
			case textview.Subscript:
				walkInlines(v.Content, st.Merge(core.Style{VerticalAlign: core.VerticalAlignSub}))
			case textview.Small:
				walkInlines(v.Content, st)
			case textview.Link:
				walkInlines(v.Content, st)
			case textview.Image:
				appendText(emoticonAltText(v.Alt, v.Title), st)
			case textview.Custom:
				switch v.Name {
				case "mx_emoticon":
					alt := v.Attributes["alt"]
					if alt == "" {
						alt = v.Text
					}
					src := v.Attributes["src"]
					if a != nil && emojiEdge > 0 && isMXCReactionKey(src) {
						appendAttachment(alt, core.Style{VerticalAlign: core.VerticalAlignMiddle}, inlinePreviewEmoji{
							app:  a,
							mxc:  id.ContentURIString(src),
							alt:  alt,
							edge: emojiEdge,
						})
					} else {
						appendText(alt, st)
					}
				case "mx_mention":
					label := strings.TrimSpace(v.Attributes["label"])
					if label == "" {
						label = v.Attributes["user_id"]
					}
					appendText(label, st)
				case "mx_room":
					label := strings.TrimSpace(v.Attributes["label"])
					if label == "" {
						label = v.Attributes["target"]
					}
					appendText(label, st)
				default:
					if len(v.Content) > 0 {
						walkInlines(v.Content, st)
					} else {
						appendText(v.Text, st)
					}
				}
			}
		}
	}

	var walkBlocks func([]textview.Block)
	walkBlocks = func(blocks []textview.Block) {
		for _, blk := range blocks {
			switch b := blk.(type) {
			case textview.Paragraph:
				walkInlines(b.Content, baseStyle)
			case textview.Heading:
				walkInlines(b.Content, baseStyle.Merge(core.Style{FontWeight: core.FontWeightBold}))
			case textview.Blockquote:
				walkBlocks(b.Children)
			case textview.List:
				for _, it := range b.Items {
					walkBlocks(it.Children)
				}
			case textview.CodeBlock:
				appendText(b.Code, baseStyle.Merge(core.Style{FontFamily: monoFont}))
			case textview.Math:
				if tex := strings.TrimSpace(b.TeX); tex != "" {
					appendAttachment("$"+tex+"$", baseStyle, inlinePreviewFormula{source: tex})
				}
			case textview.Table:
				for _, c := range b.Head {
					walkInlines(c.Content, baseStyle)
				}
				for _, row := range b.Rows {
					for _, c := range row {
						walkInlines(c.Content, baseStyle)
					}
				}
			case textview.Details:
				walkInlines(b.Summary, baseStyle)
				walkBlocks(b.Children)
			case textview.Custom:
				if len(b.Content) > 0 {
					walkInlines(b.Content, baseStyle)
				} else if len(b.Children) > 0 {
					walkBlocks(b.Children)
				} else {
					appendText(b.Text, baseStyle)
				}
			}
		}
	}

	walkBlocks(doc.Blocks)
	return spans
}

// previewRichSpans renders a MessagePreview into single-line rich spans when
// its formatted HTML is available, falling back to plain text otherwise.
func (a *App) previewRichSpans(p state.MessagePreview, plain string, bg, fg core.Color, style core.Style, emojiEdge core.Points) []core.Span {
	if p.Kind == state.PreviewText && strings.TrimSpace(p.FormattedBody) != "" {
		if spans := a.singleLineRichSpans(p.FormattedBody, bg, fg, style, emojiEdge); len(spans) > 0 {
			return spans
		}
	}
	return []core.Span{{Content: plain, Style: style}}
}
