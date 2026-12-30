// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"iter"
	"strings"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"maunium.net/go/mautrix/event"

	"crychic/internal/mdmath"
)

// Draft is an immutable authored message, caption, topic, or bio: either a
// live Rich Text AST (Doc != nil) or raw Markdown source text (Markdown).
type Draft struct {
	Doc      *richeditor.Node
	Markdown string
}

// RichDraft wraps an immutable Rich Text document AST.
func RichDraft(doc *richeditor.Node) Draft {
	return Draft{Doc: doc}
}

// MarkdownDraft wraps raw Markdown (or plain) source text.
func MarkdownDraft(md string) Draft {
	return Draft{Markdown: md}
}

// IsRich reports whether d holds a live Rich Text AST.
func (d Draft) IsRich() bool {
	return d.Doc != nil
}

// IsEmpty reports whether d has zero content (empty string or a single empty
// paragraph), distinguishing whitespace-only drafts from completely empty ones.
func (d Draft) IsEmpty() bool {
	if d.Doc != nil {
		if d.Doc.ChildCount() == 0 {
			return true
		}
		if d.Doc.ChildCount() == 1 {
			first := d.Doc.FirstChild()
			return first.Type != nil && first.Type.Name == "paragraph" && first.ChildCount() == 0
		}
		return false
	}
	return d.Markdown == ""
}

// IsBlank reports whether d contains no visible text or leaf nodes.
func (d Draft) IsBlank() bool {
	if d.Doc != nil {
		return IsBlankDoc(d.Doc)
	}
	return strings.TrimSpace(d.Markdown) == ""
}

// RawText returns d's unescaped text content without Markdown formatting
// markers, suitable for slash-command detection and token presence checks.
func (d Draft) RawText() string {
	if d.Doc != nil {
		return EncodePlainText(d.Doc)
	}
	return d.Markdown
}

// PlainText returns clean human-readable plain text with no Markdown escapes.
func (d Draft) PlainText() string {
	if d.Doc != nil {
		return EncodeMatrix(d.Doc, EncodeOptions{PlainOnly: true}).Body
	}
	return d.Markdown
}

// MarkdownText returns d as Matrix-flavored Markdown, serializing Doc lazily
// only when needed (mode switching, clipboard copy, or persistence).
func (d Draft) MarkdownText() string {
	if d.Doc != nil {
		return EncodeMarkdown(d.Doc)
	}
	return d.Markdown
}

// Trimmed returns a Draft with leading/trailing whitespace trimmed when
// backed by raw Markdown; rich AST drafts already trim empty edge blocks on
// encode.
func (d Draft) Trimmed() Draft {
	if d.Doc != nil {
		return d
	}
	return Draft{Markdown: strings.TrimSpace(d.Markdown)}
}

// Equal reports whether d and other represent the same content.
func (d Draft) Equal(other Draft) bool {
	if d.Doc != nil && other.Doc != nil {
		if d.Doc == other.Doc {
			return true
		}
		return d.Doc.Eq(other.Doc)
	}
	if d.Doc == nil && other.Doc == nil {
		return d.Markdown == other.Markdown
	}
	return strings.TrimSpace(d.MarkdownText()) == strings.TrimSpace(other.MarkdownText())
}

// StripSlashEscape removes one leading '/' from a "//"-escaped draft while
// preserving all Rich Text formatting marks and nodes.
func (d Draft) StripSlashEscape() Draft {
	if d.Doc != nil {
		return Draft{Doc: StripSlashEscape(d.Doc)}
	}
	trimmed := strings.TrimLeft(d.Markdown, " \t")
	if !strings.HasPrefix(trimmed, "//") {
		return d
	}
	wsLen := len(d.Markdown) - len(trimmed)
	return Draft{Markdown: d.Markdown[:wsLen] + trimmed[1:]}
}

// EncodeMatrix encodes d into a Matrix m.text message payload. Rich AST drafts
// encode directly without any Markdown round-trip; Markdown drafts decode via
// DecodeMarkdownWithOptions first (unless opts.PlainOnly is set).
func (d Draft) EncodeMatrix(opts EncodeOptions) *event.MessageEventContent {
	if d.Doc != nil {
		return EncodeMatrix(d.Doc, opts)
	}
	if opts.PlainOnly {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    d.Markdown,
		}
	}
	doc, err := DecodeMarkdownWithOptions(MessageSchema(), d.Markdown, DecodeOptions{
		ResolveUserDisplayName: opts.ResolveUserDisplayName,
		ResolveEmote:           opts.ResolveEmote,
	})
	if err != nil || doc == nil {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    d.Markdown,
		}
	}
	return EncodeMatrix(doc, opts)
}

// ProseSpan is a single prose text run in a Draft outside code blocks, inline
// code, math formulas, mentions, and custom emote atoms.
type ProseSpan struct {
	Text      string
	LinkHref  string // non-empty when the span carries a link mark
	InSpoiler bool   // true when the span carries a spoiler mark
}

// ProseSpans yields each non-code prose text span in d in document order.
// Rich Text drafts walk Doc directly; Markdown drafts decode via
// DecodeMarkdown so both modes share the same code, link, and spoiler rules.
func (d Draft) ProseSpans() iter.Seq[ProseSpan] {
	return func(yield func(ProseSpan) bool) {
		doc := d.Doc
		if doc == nil {
			if d.Markdown == "" {
				return
			}
			var err error
			doc, err = DecodeMarkdown(MessageSchema(), d.Markdown)
			if err != nil || doc == nil {
				yield(ProseSpan{Text: d.Markdown})
				return
			}
		}
		var walk func(n *richeditor.Node) bool
		walk = func(n *richeditor.Node) bool {
			if n == nil {
				return true
			}
			if n.Type != nil {
				if n.Type.Spec.Code {
					return true
				}
				switch n.Type.Name {
				case NodeMathBlock, NodeMathInline, NodeMention, NodeRoomMention, NodeCustomEmote:
					return true
				}
			}
			if n.IsText() {
				var span ProseSpan
				for _, mk := range n.Marks {
					if mk.Type == nil {
						continue
					}
					switch mk.Type.Name {
					case "code":
						return true
					case "link":
						if href, ok := mk.Attrs["href"].(string); ok {
							span.LinkHref = strings.TrimSpace(href)
						}
					case MarkSpoiler:
						span.InSpoiler = true
					}
				}
				span.Text = n.Text
				return yield(span)
			}
			for _, child := range n.Content.Content {
				if !walk(child) {
					return false
				}
			}
			return true
		}
		walk(doc)
	}
}

// ReplaceEmote replaces every bare :token: occurrence in d's prose (outside
// code blocks, inline code, links, math formulas, and resolved customEmote
// atoms) with either a resolved customEmote atom (Rich Text) / :shortcode:
// (Markdown) when emote is non-nil, or literal unicode text otherwise.
// Returns d unchanged when no matching token was found.
func (d Draft) ReplaceEmote(token string, emote *EmoteInfo, unicode string) (Draft, bool) {
	if token == "" {
		return d, false
	}
	if d.Doc != nil {
		updated, changed := replaceEmoteInDoc(d.Doc, token, emote, unicode)
		if !changed {
			return d, false
		}
		return RichDraft(updated), true
	}
	updated, changed := replaceEmoteInMarkdown(d.Markdown, token, emote, unicode)
	if !changed {
		return d, false
	}
	return MarkdownDraft(updated), true
}

func replaceEmoteInMarkdown(md, token string, emote *EmoteInfo, unicode string) (string, bool) {
	if md == "" || !strings.Contains(md, ":"+token+":") {
		return md, false
	}
	replacement := unicode
	if emote != nil {
		short := strings.Trim(strings.TrimSpace(emote.Shortcode), ":")
		if short == "" {
			return md, false
		}
		replacement = ":" + short + ":"
	}
	if replacement == "" {
		return md, false
	}
	src := []byte(md)
	root := matrixMarkdownParser.Parser().Parse(text.NewReader(src))
	var ranges [][2]int
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if _, _, isFormula := mdmath.AsFormula(n, src); isFormula {
			return ast.WalkSkipChildren, nil
		}
		switch v := n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.CodeSpan, *ast.HTMLBlock, *ast.RawHTML, *ast.Link, *ast.AutoLink, *ast.Image:
			return ast.WalkSkipChildren, nil
		case *mdMatrixTokenNode:
			seg := v.segment
			s := md[seg.Start:seg.Stop]
			if len(s) == len(token)+2 && s[0] == ':' && s[len(s)-1] == ':' && s[1:len(s)-1] == token {
				ranges = append(ranges, [2]int{seg.Start, seg.Stop})
			}
		case *ast.Text:
			seg := v.Segment
			s := md[seg.Start:seg.Stop]
			for i := 0; i < len(s); {
				if s[i] == ':' {
					if end := shortcodeEnd(s, i); end > 0 && s[i+1:end] == token {
						ranges = append(ranges, [2]int{seg.Start + i, seg.Start + end + 1})
						i = end + 1
						continue
					}
				}
				i++
			}
		}
		return ast.WalkContinue, nil
	})
	if len(ranges) == 0 {
		return md, false
	}
	var b strings.Builder
	b.Grow(len(md) + len(ranges)*len(replacement))
	last := 0
	for _, r := range ranges {
		if r[0] < last {
			continue
		}
		b.WriteString(md[last:r[0]])
		b.WriteString(replacement)
		last = r[1]
	}
	b.WriteString(md[last:])
	return b.String(), true
}

func replaceEmoteInDoc(doc *richeditor.Node, token string, emote *EmoteInfo, unicode string) (*richeditor.Node, bool) {
	if doc == nil || token == "" || doc.Type == nil || doc.Type.Schema == nil {
		return doc, false
	}
	s := doc.Type.Schema
	emoteType := s.Nodes[NodeCustomEmote]
	if emote != nil && (emoteType == nil || !IsValidMXC(string(emote.Src))) {
		return doc, false
	}
	if emote == nil && unicode == "" {
		return doc, false
	}
	needle := ":" + token + ":"
	changed := false

	var rewriteBlock func(n *richeditor.Node) *richeditor.Node
	rewriteBlock = func(n *richeditor.Node) *richeditor.Node {
		if n == nil || (n.Type != nil && n.Type.Spec.Code) || n.ChildCount() == 0 {
			return n
		}
		var kids []*richeditor.Node
		nodeChanged := false
		for i := range n.ChildCount() {
			c := n.Child(i)
			if c.IsText() {
				if findMark(c.Marks, "code") != nil || findMark(c.Marks, "link") != nil || !strings.Contains(c.Text, needle) {
					kids = append(kids, c)
					continue
				}
				parts := splitReplacingEmoteToken(s, c, token, emote, unicode)
				if parts != nil {
					kids = append(kids, parts...)
					nodeChanged = true
					continue
				}
				kids = append(kids, c)
				continue
			}
			rc := rewriteBlock(c)
			if rc != c {
				nodeChanged = true
			}
			kids = append(kids, rc)
		}
		if !nodeChanged {
			return n
		}
		changed = true
		if rebuilt := n.Type.Create(n.Attrs, richeditor.FragmentFrom(kids...), n.Marks); rebuilt != nil {
			return rebuilt
		}
		return n
	}

	out := rewriteBlock(doc)
	return out, changed
}

func splitReplacingEmoteToken(s *richeditor.Schema, textNode *richeditor.Node, token string, emote *EmoteInfo, unicode string) []*richeditor.Node {
	txt := textNode.Text
	var out []*richeditor.Node
	pos := 0
	matched := false
	for i := 0; i < len(txt); {
		if txt[i] == ':' {
			if end := shortcodeEnd(txt, i); end > 0 && txt[i+1:end] == token {
				if i > pos {
					out = append(out, s.Text(txt[pos:i], textNode.Marks...))
				}
				if emote != nil {
					sc := strings.Trim(strings.TrimSpace(emote.Shortcode), ":")
					if sc == "" {
						sc = token
					}
					alt := strings.TrimSpace(emote.Alt)
					if alt == "" {
						alt = sc
					}
					out = append(out, s.Nodes[NodeCustomEmote].Create(richeditor.Attrs{
						"src":       string(emote.Src),
						"shortcode": sc,
						"alt":       alt,
					}, nil, textNode.Marks))
				} else {
					out = append(out, s.Text(unicode, textNode.Marks...))
				}
				matched = true
				i = end + 1
				pos = i
				continue
			}
		}
		i++
	}
	if !matched {
		return nil
	}
	if pos < len(txt) {
		out = append(out, s.Text(txt[pos:], textNode.Marks...))
	}
	return out
}

// CloneToSchema returns doc unchanged in O(1) when it already belongs to s;
// otherwise it recursively rebinds doc's nodes and marks by name onto s
// without serializing through Markdown or HTML.
func CloneToSchema(s *richeditor.Schema, doc *richeditor.Node) *richeditor.Node {
	if s == nil || doc == nil {
		return nil
	}
	if doc.Type != nil && doc.Type.Schema == s {
		return doc
	}
	rebindMarks := func(marks []*richeditor.Mark) []*richeditor.Mark {
		if len(marks) == 0 {
			return nil
		}
		out := make([]*richeditor.Mark, 0, len(marks))
		for _, m := range marks {
			if m == nil || m.Type == nil {
				continue
			}
			mt := s.Marks[m.Type.Name]
			if mt == nil {
				continue
			}
			out = mt.Create(m.Attrs).AddToSet(out)
		}
		return out
	}
	var clone func(n *richeditor.Node) *richeditor.Node
	clone = func(n *richeditor.Node) *richeditor.Node {
		if n == nil || n.Type == nil {
			return nil
		}
		marks := rebindMarks(n.Marks)
		if n.IsText() {
			return s.Text(n.Text, marks...)
		}
		nt := s.Nodes[n.Type.Name]
		if nt == nil {
			return nil
		}
		var kids []*richeditor.Node
		if n.ChildCount() > 0 {
			kids = make([]*richeditor.Node, 0, n.ChildCount())
			for i := range n.ChildCount() {
				if c := clone(n.Child(i)); c != nil {
					kids = append(kids, c)
				}
			}
		}
		frag := richeditor.FragmentFrom(kids...)
		if nt.ValidContent(frag) {
			if rebuilt := nt.Create(n.Attrs, frag, marks); rebuilt != nil {
				return rebuilt
			}
		}
		return nt.CreateAndFill(n.Attrs, frag, marks)
	}
	return clone(doc)
}
