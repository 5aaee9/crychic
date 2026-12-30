// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package text

import (
	"errors"
	"fmt"
	"html"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ErrTaggedHTMLMismatch reports that a translation provider altered, dropped,
// duplicated, or misnested inline HTML tags or protected spans. Callers can
// fall back to plain-text segmented HTML translation when this error occurs.
var ErrTaggedHTMLMismatch = errors.New("translated HTML tags do not match source markup")

type taggedSpan struct {
	id           int
	openRaw      string
	closeRaw     string
	protected    bool
	protectedRaw string
	firstRune    rune
	lastRune     rune
}

type taggedBlock struct {
	segIdx           int // <0 means raw is emitted verbatim
	raw              string
	before           string
	after            string
	hasNoSpaceScript bool
	spans            map[int]*taggedSpan
}

// TaggedHTML keeps block structure, tag attributes, and protected subtrees
// local while exposing block-level sentences with numbered inline HTML5
// phrasing tags (<b id="1">, <a id="2">, <span id="3" translate="no">X0</span>)
// for HTML-capable translation providers.
type TaggedHTML struct {
	Segments []string
	blocks   []taggedBlock
}

var (
	voidHTMLTags      = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"}
	protectedHTMLTags = []string{"mx-reply", "code", "pre", "script", "style", "svg", "math", "textarea"}
)

func isVoidHTMLTag(name string) bool {
	return slices.Contains(voidHTMLTags, strings.ToLower(name))
}

func isProtectedNode(n *nethtml.Node) bool {
	if slices.Contains(protectedHTMLTags, strings.ToLower(n.Data)) {
		return true
	}
	for _, attr := range n.Attr {
		if attr.Key == "data-mx-maths" ||
			attr.Key == "translate" && strings.EqualFold(attr.Val, "no") ||
			attr.Key == "class" && slices.Contains(strings.Fields(attr.Val), "notranslate") ||
			strings.EqualFold(n.Data, "a") && attr.Key == "href" && matrixLink(attr.Val) {
			return true
		}
	}
	return false
}

func canonicalInlineTag(name string) string {
	switch strings.ToLower(name) {
	case "b", "strong":
		return "b"
	case "i", "em":
		return "i"
	case "del", "s", "strike":
		return "del"
	case "u":
		return "u"
	case "a":
		return "a"
	case "sub":
		return "sub"
	case "sup":
		return "sup"
	default:
		return "span"
	}
}

func renderNode(n *nethtml.Node) string {
	var b strings.Builder
	_ = nethtml.Render(&b, n)
	return b.String()
}

func renderOpenTag(n *nethtml.Node) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(n.Data)
	for _, a := range n.Attr {
		b.WriteByte(' ')
		b.WriteString(a.Key)
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(a.Val))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	return b.String()
}

func nodeVisibleText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(cur *nethtml.Node) {
		if cur.Type == nethtml.TextNode {
			b.WriteString(cur.Data)
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// PrepareTaggedHTML converts a Matrix HTML fragment into block-level segments
// with sanitized inline HTML5 tags while keeping all attributes, links, code,
// math, mentions, emotes, and non-translatable blocks strictly local.
func PrepareTaggedHTML(source string) (TaggedHTML, error) {
	ctx := &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Div, Data: "div"}
	roots, err := nethtml.ParseFragment(strings.NewReader(source), ctx)
	if err != nil {
		return TaggedHTML{}, fmt.Errorf("parse translation HTML: %w", err)
	}

	doc := TaggedHTML{}

	flushInline := func(nodes []*nethtml.Node) {
		if len(nodes) == 0 {
			return
		}
		var segBuf strings.Builder
		var spans map[int]*taggedSpan
		nextID, nextPH := 1, 0
		hasLetters := false
		hasNoSpace := false

		allocProtected := func(raw, visible string) {
			if spans == nil {
				spans = make(map[int]*taggedSpan)
			}
			id := nextID
			nextID++
			f, l := edgeRunes(strings.TrimSpace(visible))
			spans[id] = &taggedSpan{id: id, protected: true, protectedRaw: raw, firstRune: f, lastRune: l}
			fmt.Fprintf(&segBuf, `<span id="%d" translate="no">X%d</span>`, id, nextPH)
			nextPH++
		}

		var emitInline func(n *nethtml.Node)
		emitInline = func(n *nethtml.Node) {
			switch n.Type {
			case nethtml.TextNode:
				scanProtectedTokens(n.Data, func(plain string) {
					for _, r := range plain {
						if unicode.IsLetter(r) {
							hasLetters = true
						}
						if isNoSpaceScript(r) {
							hasNoSpace = true
						}
					}
					segBuf.WriteString(html.EscapeString(plain))
				}, func(tok string) {
					allocProtected(html.EscapeString(tok), tok)
				})
			case nethtml.ElementNode:
				if isVoidHTMLTag(n.Data) || isProtectedNode(n) {
					allocProtected(renderNode(n), nodeVisibleText(n))
					return
				}
				if spans == nil {
					spans = make(map[int]*taggedSpan)
				}
				id := nextID
				nextID++
				canon := canonicalInlineTag(n.Data)
				spans[id] = &taggedSpan{
					id:       id,
					openRaw:  renderOpenTag(n),
					closeRaw: "</" + n.Data + ">",
				}
				fmt.Fprintf(&segBuf, `<%s id="%d">`, canon, id)
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					emitInline(c)
				}
				fmt.Fprintf(&segBuf, "</%s>", canon)
			default:
				allocProtected(renderNode(n), "")
			}
		}

		for _, n := range nodes {
			emitInline(n)
		}
		if !hasLetters {
			var raw strings.Builder
			for _, n := range nodes {
				_ = nethtml.Render(&raw, n)
			}
			doc.blocks = append(doc.blocks, taggedBlock{segIdx: -1, raw: raw.String()})
			return
		}
		segStr := segBuf.String()
		trimmed := strings.TrimSpace(segStr)
		before, after, _ := strings.Cut(segStr, trimmed)
		doc.blocks = append(doc.blocks, taggedBlock{
			segIdx:           len(doc.Segments),
			before:           before,
			after:            after,
			hasNoSpaceScript: hasNoSpace,
			spans:            spans,
		})
		doc.Segments = append(doc.Segments, trimmed)
	}

	var walkSiblings func(nodes []*nethtml.Node)
	walkSiblings = func(nodes []*nethtml.Node) {
		var inlineRun []*nethtml.Node
		for _, n := range nodes {
			if n.Type == nethtml.ElementNode && isBlockBoundaryTag(n.Data) {
				flushInline(inlineRun)
				inlineRun = nil
				if isVoidHTMLTag(n.Data) || isProtectedNode(n) {
					doc.blocks = append(doc.blocks, taggedBlock{segIdx: -1, raw: renderNode(n)})
					continue
				}
				doc.blocks = append(doc.blocks, taggedBlock{segIdx: -1, raw: renderOpenTag(n)})
				var kids []*nethtml.Node
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					kids = append(kids, c)
				}
				walkSiblings(kids)
				doc.blocks = append(doc.blocks, taggedBlock{segIdx: -1, raw: "</" + n.Data + ">"})
				continue
			}
			inlineRun = append(inlineRun, n)
		}
		flushInline(inlineRun)
	}

	walkSiblings(roots)
	return doc, nil
}

// Restore validates translated tagged HTML segments against the original tag
// table and reconstructs the Matrix HTML with all original attributes and
// protected subtrees restored verbatim. Any missing, duplicated (for protected
// spans), unknown, or misnested tag returns an error wrapping ErrTaggedHTMLMismatch.
func (doc TaggedHTML) Restore(translated []string) (string, error) {
	if len(translated) != len(doc.Segments) {
		return "", fmt.Errorf("got %d translated tagged HTML segments, want %d", len(translated), len(doc.Segments))
	}
	var out strings.Builder
	for _, blk := range doc.blocks {
		if blk.segIdx < 0 {
			out.WriteString(blk.raw)
			continue
		}
		restored, err := restoreTaggedSegment(translated[blk.segIdx], blk.spans, blk.hasNoSpaceScript)
		if err != nil {
			return "", err
		}
		out.WriteString(blk.before)
		out.WriteString(restored)
		out.WriteString(blk.after)
	}
	return out.String(), nil
}

func parseTagID(token nethtml.Token) (int, bool) {
	for _, attr := range token.Attr {
		if attr.Key == "id" {
			id, err := strconv.Atoi(strings.TrimSpace(attr.Val))
			if err != nil || id <= 0 {
				return 0, false
			}
			return id, true
		}
	}
	return 0, false
}

func restoreTaggedSegment(translated string, spans map[int]*taggedSpan, hasNoSpaceScript bool) (string, error) {
	tokenizer := nethtml.NewTokenizer(strings.NewReader(translated))
	seen := make(map[int]int, len(spans))
	type openFrame struct {
		span      *taggedSpan
		openedTag string
	}
	var openStack []openFrame
	var out []byte
	var prevDstLast rune
	prevHadSpace := true
	sawTagSinceText := false
	splitPos := 0
	skipProtectedDepth := 0
	skipProtectedTag := ""

	maybeInsertBoundarySpace := func(firstOut rune) {
		if !hasNoSpaceScript || !sawTagSinceText || prevHadSpace || firstOut == 0 || unicode.IsSpace(firstOut) {
			return
		}
		if endsSpaceDelimitedWord(prevDstLast) && startsSpaceDelimitedWord(firstOut) {
			out = slices.Insert(out, splitPos, ' ')
		}
	}

	for {
		kind := tokenizer.Next()
		if kind == nethtml.ErrorToken {
			if tokenizer.Err() == io.EOF {
				break
			}
			return "", fmt.Errorf("%w: %v", ErrTaggedHTMLMismatch, tokenizer.Err())
		}

		if skipProtectedDepth > 0 {
			switch kind {
			case nethtml.StartTagToken:
				token := tokenizer.Token()
				if !isVoidHTMLTag(token.Data) && strings.EqualFold(token.Data, skipProtectedTag) {
					skipProtectedDepth++
				}
			case nethtml.EndTagToken:
				name, _ := tokenizer.TagName()
				if strings.EqualFold(string(name), skipProtectedTag) {
					skipProtectedDepth--
				}
			}
			continue
		}

		switch kind {
		case nethtml.TextToken:
			decoded := html.UnescapeString(string(tokenizer.Raw()))
			if decoded != "" {
				firstOut, lastOut := edgeRunes(decoded)
				maybeInsertBoundarySpace(firstOut)
				if unicode.IsSpace(lastOut) {
					prevDstLast = 0
					prevHadSpace = true
				} else {
					prevDstLast = lastOut
					prevHadSpace = false
				}
				sawTagSinceText = false
			}
			out = append(out, html.EscapeString(decoded)...)
			splitPos = len(out)

		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			token := tokenizer.Token()
			id, ok := parseTagID(token)
			if !ok {
				return "", fmt.Errorf("%w: tag <%s> missing id", ErrTaggedHTMLMismatch, token.Data)
			}
			sp := spans[id]
			if sp == nil {
				return "", fmt.Errorf("%w: unknown tag id %d", ErrTaggedHTMLMismatch, id)
			}
			seen[id]++
			if sp.protected {
				if seen[id] > 1 {
					return "", fmt.Errorf("%w: duplicated protected span %d", ErrTaggedHTMLMismatch, id)
				}
				sawTagSinceText = true
				maybeInsertBoundarySpace(sp.firstRune)
				out = append(out, sp.protectedRaw...)
				splitPos = len(out)
				if sp.lastRune != 0 {
					prevDstLast = sp.lastRune
					prevHadSpace = false
					sawTagSinceText = true
				}
				if kind == nethtml.StartTagToken && !isVoidHTMLTag(token.Data) {
					skipProtectedDepth = 1
					skipProtectedTag = token.Data
				}
				continue
			}
			if kind == nethtml.SelfClosingTagToken {
				out = append(out, sp.openRaw...)
				out = append(out, sp.closeRaw...)
				splitPos = len(out)
				sawTagSinceText = true
				continue
			}
			openStack = append(openStack, openFrame{span: sp, openedTag: token.Data})
			// Keep splitPos before opening tags so inserted spaces sit outside them.
			out = append(out, sp.openRaw...)
			sawTagSinceText = true

		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			if len(openStack) == 0 {
				return "", fmt.Errorf("%w: unexpected closing tag </%s>", ErrTaggedHTMLMismatch, string(name))
			}
			top := openStack[len(openStack)-1]
			if !strings.EqualFold(string(name), top.openedTag) {
				return "", fmt.Errorf("%w: closing tag </%s> does not match <%s id=\"%d\">", ErrTaggedHTMLMismatch, string(name), top.openedTag, top.span.id)
			}
			openStack = openStack[:len(openStack)-1]
			out = append(out, top.span.closeRaw...)
			// Move splitPos after closing tags so inserted spaces sit outside them.
			splitPos = len(out)
			sawTagSinceText = true

		default:
			return "", fmt.Errorf("%w: unexpected token in translated HTML", ErrTaggedHTMLMismatch)
		}
	}

	if skipProtectedDepth != 0 {
		return "", fmt.Errorf("%w: unclosed protected span", ErrTaggedHTMLMismatch)
	}
	if len(openStack) != 0 {
		return "", fmt.Errorf("%w: unclosed formatting tag id %d", ErrTaggedHTMLMismatch, openStack[len(openStack)-1].span.id)
	}
	for id, sp := range spans {
		count := seen[id]
		if sp.protected {
			if count != 1 {
				return "", fmt.Errorf("%w: protected span %d appeared %d times", ErrTaggedHTMLMismatch, id, count)
			}
		} else if count < 1 {
			return "", fmt.Errorf("%w: formatting span %d missing", ErrTaggedHTMLMismatch, id)
		}
	}
	return string(out), nil
}
