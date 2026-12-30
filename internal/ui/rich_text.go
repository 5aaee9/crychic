// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"image"
	"os"
	"strconv"
	"strings"

	"github.com/caelyreth/untie"
	"github.com/firede/limu"
	limudiagram "github.com/firede/limu/diagram"
	"github.com/firede/limu/layout"
	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/mediacodec"
	"crychic/internal/mxhtml"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

const (
	mermaidLanguage = "mermaid"
	// diagramCollapsedHeight is how much of a taller diagram shows at first.
	diagramCollapsedHeight core.Points = 360
	// diagramMaxSide keeps a canvas within what every platform can back.
	diagramMaxSide = 6000
)

// Anyone in a room can send a formula or a diagram, and the UI thread lays
// them out, so these bound its work. A few hundred bytes of nested macros or
// of nodes joined with & otherwise expand to thousands of parts.
var (
	formulaLimits = untie.Limits{
		MaxSourceBytes:     8 << 10,
		MaxMacroExpansions: 1_000,
		MaxExpandedTokens:  20_000,
	}
	diagramLimits = limudiagram.Options{Limit: 8_000, MaxEdges: 300}
	// diagramSeries orders identity colors for charts, whose neighbouring parts
	// need hues further apart than neighbouring identities have.
	diagramSeries = [8]int{0, 4, 3, 7, 9, 2, 6, 5}
)

// richTextPlugins returns the app-wide textview plugins for math formulas
// (TeX/Typst via Untie) and Mermaid diagrams (via limu). Provided once at the
// root scope via textview.Provide, every TextView in the app uses them.
func (a *App) richTextPlugins() []textview.Plugin {
	return []textview.Plugin{
		{RenderMath: a.renderFormula},
		{CodeLanguage: mermaidLanguage, RenderCode: a.renderDiagram},
	}
}

// richTextViewOptions configures Crychic's unified rich-text display view.
type richTextViewOptions struct {
	TestID            string
	Document          textview.Document
	DocumentFunc      func() textview.Document
	MsgAt             func() *state.Message
	HoveredLink       *core.Signal[string]
	LinkContextMenu   bool
	CustomSpan        func(textview.Custom) (core.Span, bool)
	OnTextSelection   func(core.TextSelection)
	OnLinkPress       func(textview.LinkPressEvent)
	Highlighter       textview.Highlighter
	CodeBlockMaxLines int
	StyleOf           func(textview.Part) core.Style
	TextScale         func() float32
}

// richTextView renders a Matrix or Markdown rich document through textview
// with consistent spoiler tooltips, safe link handling, code highlighting,
// and nsgo-rich formulas and diagrams (supplied via richTextPlugins).
func (a *App) richTextView(cx *core.Scope, opts richTextViewOptions) core.Node {
	hoveredLink := opts.HoveredLink
	if opts.LinkContextMenu && hoveredLink == nil {
		hoveredLink = core.NewSignal(cx, "")
	}
	highlighter := opts.Highlighter
	if highlighter == nil {
		highlighter = highlight.New(cx)
	}
	maxCodeLines := opts.CodeBlockMaxLines
	if maxCodeLines == 0 {
		maxCodeLines = messageCodeBlockMaxLines
	}
	styleOf := opts.StyleOf
	if styleOf == nil {
		scale := opts.TextScale
		if scale == nil {
			scale = func() float32 { return 1 }
		}
		styleOf = func(part textview.Part) core.Style {
			var msg *state.Message
			if opts.MsgAt != nil {
				msg = opts.MsgAt()
			}
			return a.messageTextViewStyle(part, msg, scale())
		}
	}
	onLinkPress := opts.OnLinkPress
	if onLinkPress == nil {
		onLinkPress = func(ev textview.LinkPressEvent) {
			if isSafeExternalURL(ev.URL) && core.CheckLinkURL(ev.URL) == nil {
				cx.OpenURL(ev.URL, nil)
			}
		}
	}
	view := textview.TextView{
		TestID:       opts.TestID,
		Document:     opts.Document,
		DocumentFunc: opts.DocumentFunc,
		CustomSpan: func(c textview.Custom) core.Span {
			if opts.CustomSpan != nil {
				if span, ok := opts.CustomSpan(c); ok {
					return span
				}
			}
			return a.linkCustomSpan(cx, c, opts.MsgAt, hoveredLink)
		},
		SpoilerTooltip: func(reason string) core.Node {
			return a.tooltipFunc(func() string { return reason })
		},
		Selectable:        true,
		OnTextSelection:   opts.OnTextSelection,
		OnLinkPress:       onLinkPress,
		OpenLinks:         false,
		Highlighter:       highlighter,
		CodeBlockMaxLines: maxCodeLines,
		StyleOf:           styleOf,
	}
	if opts.LinkContextMenu {
		return a.adwLinkContextMenu(cx, view, hoveredLink)
	}
	return view
}

func (a *App) renderFormula(cx *core.Scope, m textview.Math) core.Node {
	view := formula.View{
		Source:     m.TeX,
		Display:    m.Display,
		ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
		TestID:     "formula",
	}
	if !m.Display {
		return view
	}
	return startAligned(cx, view)
}

// renderDiagram draws a Mermaid diagram without the links and images its
// source asks for: following them would open unchecked URLs and tell their
// hosts who reads the message.
func (a *App) renderDiagram(cx *core.Scope, code textview.CodeBlock) core.Node {
	inner := new(core.Ref)
	expanded := core.NewSignal(cx, false)
	tall := core.NewSignal(cx, false)
	// The outer style first runs before the inner ref is mounted.
	cx.Effect(func() {
		box, ok := inner.ContentBox()
		// A slightly taller one shows whole, as the button would take the room saved.
		tall.Set(ok && box.Size.Height > uiPt(diagramCollapsedHeight*4/3))
	})
	return startAligned(cx, core.View{
		Style: core.Style{AlignItems: core.AlignStart, Gap: uiPt(4)},
		Children: []core.Node{
			core.View{
				// A press goes to the message, as on its text.
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					if !tall.Get() || expanded.Get() {
						return core.Style{}
					}
					return core.Style{Height: core.Pt(uiPt(diagramCollapsedHeight)), Overflow: core.Hidden}
				},
				Children: []core.Node{core.View{
					Ref:   inner,
					Style: core.Style{FlexShrink: core.NoShrink},
					Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node {
						return diagram.View{
							Source:     code.Code,
							FontSize:   a.chatTextPt(uiPt(13)),
							ThemeFunc:  a.diagramTheme,
							NoLinks:    true,
							NoImages:   true,
							ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
							TestID:     "diagram",
						}
					})},
				}},
			},
			core.Show{When: tall.Get, Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButton(cx, func() string {
					if expanded.Get() {
						return locales.MsgDiagramShowLess(cx)
					}
					return locales.MsgDiagramShowAll(cx)
				}, adwButtonFlat, func() { expanded.Set(!expanded.GetUntracked()) })
			}},
		},
	})
}

func (a *App) diagramTheme() *diagram.Theme {
	p := a.roles()
	theme := &diagram.Theme{
		Background: p.View,
		Text:       p.Text,
		Muted:      p.TextMuted,
		Line:       p.TextSubtle,
		Surface:    p.Card,
		SurfaceAlt: p.Fill,
		Border:     p.FillStronger,
		Accent:     p.Accent,
		Critical:   p.Danger,
		Radius:     float32(uiPt(6)),
	}
	for i, identity := range diagramSeries {
		theme.Series[i] = p.IdentityColor(identity)
	}
	return theme
}

// startAligned puts drawing, which a text view centers in its block, at the
// block's start like the rest of a message.
func startAligned(cx *core.Scope, drawing core.Node) core.Node {
	blockWidth := textview.BlockWidth(cx)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{MinWidth: core.Pt(blockWidth()), AlignItems: core.AlignStart}
		},
		Children: []core.Node{drawing},
	}
}

// displayDocument is doc as text views show it: links, pills and emoticons as
// custom nodes, and formulas or diagrams that cannot be drawn safely as code.
func displayDocument(doc textview.Document) textview.Document {
	return undrawableAsCode(rewriteDocumentLinks(doc))
}

// undrawableAsCode shows the source of formulas and diagrams that have errors
// or exceed their limits, rather than letting untrusted input stall layout.
func undrawableAsCode(doc textview.Document) textview.Document {
	return mapDocument(doc, undrawableInlinesAsCode, func(b textview.Block) textview.Block {
		switch v := b.(type) {
		case textview.Math:
			if !drawableFormula(v.TeX, untie.Display) {
				return textview.CodeBlock{Language: "latex", Code: v.TeX}
			}
		case textview.CodeBlock:
			if strings.EqualFold(v.Language, mermaidLanguage) && !drawableDiagram(v.Code) {
				// The language is what has the diagram plugin draw it.
				v.Language = ""
				return v
			}
		}
		return b
	})
}

func undrawableInlinesAsCode(inlines []textview.Inline) []textview.Inline {
	return mapInlineTree(inlines, func(in textview.Inline, recurse func([]textview.Inline) []textview.Inline) []textview.Inline {
		switch v := in.(type) {
		case textview.Math:
			if !drawableFormula(v.TeX, untie.Inline) {
				return []textview.Inline{textview.Code{Code: v.TeX}}
			}
		case textview.Span:
			v.Content = recurse(v.Content)
			return []textview.Inline{v}
		case textview.Spoiler:
			v.Content = recurse(v.Content)
			return []textview.Inline{v}
		}
		return []textview.Inline{in}
	})
}

func drawableFormula(tex string, mode untie.Mode) bool {
	return !untie.ParseTeX(tex, mode, untie.ParseOptions{Limits: formulaLimits}).HasErrors()
}

func drawableDiagram(source string) bool {
	d, err := limu.Parse(source, diagramLimits)
	if err != nil {
		return false
	}
	scene, err := d.Layout(&layout.Options{NoLinks: true, NoImages: true})
	if err != nil {
		return false
	}
	return max(scene.Width, scene.Height) <= diagramMaxSide
}

// topicDocument parses a RoomTopic into a textview.Document using the same
// pipeline for both full room details and the single-line header subtitle:
// MSC3765 HTML when present, otherwise Markdown (with raw HTML disabled).
func topicDocument(topic matrix.RoomTopic, bg, fg core.Color) textview.Document {
	if strings.TrimSpace(topic.HTML) != "" {
		return readableDocumentColors(displayDocument(normalizeTopicDocument(mxhtml.Parse(topic.HTML))), bg, fg)
	}
	return displayDocument(normalizeTopicDocument(textview.ParseWith(topic.Plain, textview.Options{NoHTML: true})))
}

const (
	// previewThumbMaxEdge bounds tiny inline thumbnails in one-line previews.
	previewThumbMaxEdge = 64
	// previewThumbMaxBytes caps downloading an un-thumbnailed encrypted upload
	// or sticker just to show a tiny inline preview.
	previewThumbMaxBytes = 2 << 20
	// localPreviewThumbMaxBytes bounds reading a local shared image from disk
	// to decode an inline preview thumbnail.
	localPreviewThumbMaxBytes = 32 << 20
)

// previewThumbMediaRef converts a PreviewThumb into a budgeted media.Ref.
// Unencrypted images use the homeserver's /thumbnail endpoint; encrypted images
// use their uploaded thumbnail_file when present, or the original upload only
// if its byte size fits within previewThumbMaxBytes.
func previewThumbMediaRef(t state.PreviewThumb) (media.Ref, bool) {
	if t.IsSticker {
		if t.MXC == "" || t.Size > previewThumbMaxBytes {
			return media.Ref{}, false
		}
		return media.Ref{MXC: t.MXC, File: t.File, MIME: t.MIME, Use: media.Emoji, Size: previewThumbMaxEdge}, true
	}
	still := false
	if t.File == nil && t.MXC != "" {
		return media.Ref{MXC: t.MXC, Animated: &still, Use: media.Inline, Size: previewThumbMaxEdge}, true
	}
	if t.ThumbMXC != "" {
		return media.Ref{MXC: t.ThumbMXC, File: t.ThumbFile, MIME: t.ThumbMIME, Animated: &still, Use: media.Inline, Size: previewThumbMaxEdge}, true
	}
	if t.MXC != "" && t.Size > 0 && t.Size <= previewThumbMaxBytes {
		return media.Ref{MXC: t.MXC, File: t.File, MIME: t.MIME, Animated: &still, Use: media.Inline, Size: previewThumbMaxEdge}, true
	}
	return media.Ref{}, false
}

// resolvePreviewThumbs filters thumbs to those allowed by mediaPreviewPolicy
// and within the preview size budget, falling back to a cached URL social
// preview image when previewURL is set.
func (a *App) resolvePreviewThumbs(roomID id.RoomID, eventID id.EventID, thumbs []state.PreviewThumb, previewURL string) []state.PreviewThumb {
	if a == nil {
		return nil
	}
	if p := a.mediaPreviewPolicy(); p != nil && !p.ShouldShowMedia(roomID, eventID) {
		return nil
	}
	var out []state.PreviewThumb
	for _, t := range thumbs {
		if _, ok := previewThumbMediaRef(t); ok {
			out = append(out, t)
		}
	}
	if len(out) == 0 && previewURL != "" && a.matrix != nil {
		if lp := a.matrix.PeekURLPreview(previewURL); lp != nil {
			if t, ok := state.PreviewThumbFromLinkPreview(lp); ok {
				if _, ok := previewThumbMediaRef(t); ok {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// inlinePreviewThumb renders a compact inline photo/video/sticker/link-preview
// thumbnail inside a single-line preview. Because it is a comparable value
// struct, nsgo keeps its mounted view and scope across updates.
type inlinePreviewThumb struct {
	app      *App
	thumb    state.PreviewThumb
	edge     core.Points
	gapRight core.Points
}

func (e inlinePreviewThumb) Render(cx *core.Scope) core.Node {
	fit := core.Cover
	if e.thumb.IsSticker {
		fit = core.Contain
	}
	iconSize := func() core.Points { return e.edge * 0.7 }
	placeholder := func(*core.Scope) core.Node {
		return core.Icon{
			SVG: lucide.Image(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: iconSize(), Color: e.app.roles().TextMuted}
			},
		}
	}
	var content core.Node
	if e.thumb.LocalPath != "" {
		path := e.thumb.LocalPath
		decoded := core.NewResource(cx, func() (string, bool) { return path, path != "" }, func(ctx context.Context, p string, _ core.ResourceInfo) (*image.RGBA, error) {
			st, err := os.Stat(p)
			if err != nil || st.Size() <= 0 || st.Size() > localPreviewThumbMaxBytes {
				return nil, err
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			return mediacodec.Decode(ctx, raw, previewThumbMaxEdge)
		})
		content = core.Show{
			When: func() bool { rgba, ok := decoded.Get(); return ok && rgba != nil },
			Then: func(*core.Scope) core.Node {
				return core.Image{
					SourceFunc: func() core.ImageSource {
						if rgba, ok := decoded.Get(); ok && rgba != nil {
							return core.ImageSource{Pixels: rgba, Version: 1, Frozen: true}
						}
						return core.ImageSource{}
					},
					ResizeMode: fit,
					Style:      fillBox,
				}
			},
			Else: placeholder,
		}
	} else {
		picture := e.app.trackMedia(cx, func() media.Ref {
			ref, _ := previewThumbMediaRef(e.thumb)
			return ref
		}, nil)
		content = picture.View(mediaViewSpec{
			Fit:         fit,
			Style:       fillBox,
			Failed:      e.app.mediaFailedIconFunc(iconSize),
			Placeholder: placeholder,
		})
	}
	return core.View{
		TestID: "preview-inline-thumb",
		StyleFunc: func() core.Style {
			st := core.Style{
				Width:          core.Pt(e.edge),
				Height:         core.Pt(e.edge),
				Margin:         core.Edges{Right: e.gapRight},
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
			if !e.thumb.IsSticker {
				st.CornerRadius = uiPt(3)
				st.Overflow = core.Hidden
				st.Background = e.app.roles().Fill
			}
			return st
		},
		Children: []core.Node{content},
	}
}

// prependPreviewThumbs prepends inline thumbnail custom nodes (plus a trailing
// space when the document has text) to the first paragraph of doc.
func prependPreviewThumbs(doc textview.Document, thumbs []state.PreviewThumb) textview.Document {
	if len(thumbs) == 0 {
		return doc
	}
	prefix := make([]textview.Inline, 0, len(thumbs)+1)
	for i, thumb := range thumbs {
		last := "0"
		if i == len(thumbs)-1 {
			last = "1"
		}
		prefix = append(prefix, textview.Custom{
			Name: "preview_thumb",
			Attributes: map[string]string{
				"idx":  strconv.Itoa(i),
				"last": last,
			},
			// Include the thumb value so textview's attachment keeper treats
			// different images/stickers as distinct keys when a list cell or
			// reply banner is recycled.
			Data: thumb,
		})
	}
	if len(doc.Blocks) == 0 {
		return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: prefix}}}
	}
	if p, ok := doc.Blocks[0].(textview.Paragraph); ok {
		if len(p.Content) > 0 {
			prefix = append(prefix, textview.Text{Text: " "})
		}
		inlines := make([]textview.Inline, 0, len(prefix)+len(p.Content))
		inlines = append(inlines, prefix...)
		inlines = append(inlines, p.Content...)
		doc.Blocks[0] = textview.Paragraph{Content: inlines}
	}
	return doc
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

// markdownPreviewDocument flattens plain/Markdown text (with raw HTML disabled)
// into a single-paragraph rich-text preview, for surfaces such as incoming share.
func markdownPreviewDocument(text string, bg, fg core.Color) textview.Document {
	if strings.TrimSpace(text) == "" {
		return textview.Document{}
	}
	doc := flattenDocument(readableDocumentColors(displayDocument(textview.ParseWith(text, textview.Options{NoHTML: true})), bg, fg))
	if len(doc.Blocks) > 0 {
		return doc
	}
	return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: []textview.Inline{textview.Text{Text: strings.Join(strings.Fields(text), " ")}}}}}
}

// draftPreviewDocument encodes a composer Draft through mxrich.EncodeMatrix
// and flattens it into a single-paragraph rich-text preview using the same
// mxhtml pipeline as sent message previews.
func draftPreviewDocument(draft mxrich.Draft, bg, fg core.Color) textview.Document {
	if draft.IsBlank() {
		return textview.Document{}
	}
	if !draft.IsRich() && len(draft.Markdown) > roomListDraftMaxBytes {
		draft = mxrich.MarkdownDraft(clipUTF8(draft.Markdown, roomListDraftMaxBytes))
	}
	enc := draft.EncodeMatrix(mxrich.EncodeOptions{})
	return richPreviewDocument(enc.FormattedBody, enc.Body, bg, fg)
}

// richPreviewDocument flattens Matrix formattedHTML into a single-paragraph
// textview.Document, falling back to plain text when formattedHTML is empty or
// produces no visible content.
func richPreviewDocument(formattedHTML, plain string, bg, fg core.Color) textview.Document {
	if strings.TrimSpace(formattedHTML) != "" {
		doc := flattenDocument(readableDocumentColors(displayDocument(mxhtml.Parse(formattedHTML)), bg, fg))
		if len(doc.Blocks) > 0 {
			return doc
		}
	}
	if plain == "" {
		return textview.Document{}
	}
	return textview.Document{Blocks: []textview.Block{textview.Paragraph{Content: []textview.Inline{textview.Text{Text: plain}}}}}
}

// previewDocument builds a single-paragraph textview.Document for a
// MessagePreview, falling back to plain text when no formatted HTML is present.
func previewDocument(p state.MessagePreview, plain string, bg, fg core.Color) textview.Document {
	formatted := ""
	switch p.Kind {
	case state.PreviewText, state.PreviewImage, state.PreviewVideo, state.PreviewGallery:
		formatted = p.FormattedBody
	}
	return richPreviewDocument(formatted, plain, bg, fg)
}

// replyRefDocument builds a single-paragraph rich-text preview for a replied
// message, falling back to its localized plain snippet.
func replyRefDocument(msgs locales.Messages, ref *state.ReplyRef, bg, fg core.Color) textview.Document {
	if ref == nil {
		return textview.Document{}
	}
	plain := formatReplyRefSnippet(msgs, ref)
	if ref.IsIgnored || ref.IsRedacted || ref.UnsupportedType != "" || ref.Unrenderable || ref.MsgType == string(event.MsgLocation) {
		return richPreviewDocument("", plain, bg, fg)
	}
	return richPreviewDocument(ref.FormattedBody, plain, bg, fg)
}

// messagePreviewDoc builds a flattened rich-text preview with budgeted inline
// media or social-preview thumbnails for a MessagePreview.
func (a *App) messagePreviewDoc(roomID id.RoomID, eventID id.EventID, prev state.MessagePreview, plain string, bg, fg core.Color) (textview.Document, []state.PreviewThumb) {
	doc := previewDocument(prev, plain, bg, fg)
	thumbs := a.resolvePreviewThumbs(roomID, eventID, prev.ThumbSlice(), prev.PreviewURL)
	return prependPreviewThumbs(doc, thumbs), thumbs
}

// replyPreviewDoc builds a flattened rich-text preview with budgeted inline
// thumbnails for a replied message.
func (a *App) replyPreviewDoc(msgs locales.Messages, roomID id.RoomID, ref *state.ReplyRef, bg, fg core.Color) (textview.Document, []state.PreviewThumb) {
	if ref == nil {
		return textview.Document{}, nil
	}
	doc := replyRefDocument(msgs, ref, bg, fg)
	if ref.IsIgnored || ref.IsRedacted || ref.UnsupportedType != "" || ref.Unrenderable {
		return doc, nil
	}
	thumbs := a.resolvePreviewThumbs(roomID, ref.EventID, ref.Thumbs[:min(int(ref.ThumbCount), state.MaxPreviewThumbs)], ref.PreviewURL)
	return prependPreviewThumbs(doc, thumbs), thumbs
}

// editPreviewDoc builds a flattened rich-text preview with budgeted inline
// thumbnails for the message being edited in the composer banner.
func (a *App) editPreviewDoc(e *state.EditRef, bg, fg core.Color) (textview.Document, []state.PreviewThumb) {
	if e == nil {
		return textview.Document{}, nil
	}
	doc := editRefDocument(e, bg, fg)
	thumbs := a.resolvePreviewThumbs(e.RoomID, e.EventID, e.Thumbs[:min(int(e.ThumbCount), state.MaxPreviewThumbs)], e.PreviewURL)
	return prependPreviewThumbs(doc, thumbs), thumbs
}

// editRefDocument builds a single-paragraph rich-text preview for the message
// currently being edited in the composer banner.
func editRefDocument(e *state.EditRef, bg, fg core.Color) textview.Document {
	if e == nil {
		return textview.Document{}
	}
	plain := strings.TrimSpace(e.OrigBody)
	if e.IsMediaCaption && plain == "" {
		plain = e.MediaName
	}
	plain = strings.ReplaceAll(plain, "\n", " ")
	return richPreviewDocument(e.OrigFormattedBody, plain, bg, fg)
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

func (a *App) previewCustomSpan(c textview.Custom, emojiEdge core.Points, thumbs []state.PreviewThumb) core.Span {
	switch c.Name {
	case "preview_thumb":
		thumb, ok := c.Data.(state.PreviewThumb)
		if !ok {
			idx, err := strconv.Atoi(c.Attributes["idx"])
			if err != nil || idx < 0 || idx >= len(thumbs) {
				return core.Span{}
			}
			thumb = thumbs[idx]
		}
		if a == nil || emojiEdge <= 0 {
			return core.Span{}
		}
		gap := uiPt(3)
		if c.Attributes["last"] == "1" {
			gap = 0
		}
		return core.Span{
			Style: core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: inlinePreviewThumb{
				app:      a,
				thumb:    thumb,
				edge:     emojiEdge,
				gapRight: gap,
			},
		}
	case "preview_sender", "preview_draft":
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
	return a.richPreviewTextView(
		func() (textview.Document, []state.PreviewThumb) {
			return docFunc(), nil
		},
		maxLines,
		rootStyle,
		emojiEdge,
	)
}

func (a *App) richPreviewTextView(
	docFunc func() (textview.Document, []state.PreviewThumb),
	maxLines int,
	rootStyle func() core.Style,
	emojiEdge core.Points,
) core.Node {
	var currentThumbs []state.PreviewThumb
	return textview.TextView{
		DocumentFunc: func() textview.Document {
			doc, thumbs := docFunc()
			currentThumbs = thumbs
			return doc
		},
		MaxLines: maxLines,
		CustomSpan: func(c textview.Custom) core.Span {
			return a.previewCustomSpan(c, emojiEdge, currentThumbs)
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
