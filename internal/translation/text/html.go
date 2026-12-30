// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package text

import (
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"
	"mvdan.cc/xurls/v2"

	"crychic/internal/matrix/mxlink"
)

type htmlPartKind uint8

const (
	partText     htmlPartKind = iota // translatable or raw inline text
	partOpenTag                      // inline opening HTML tag
	partCloseTag                     // inline closing HTML tag
	partBlockTag                     // block/line-break boundary tag
	partOther                        // comments, doctypes, ignored void tags
)

type htmlPart struct {
	kind     htmlPartKind
	raw      string
	index    int
	before   string
	after    string
	srcFirst rune
	srcLast  rune
}

// HTML keeps markup and protected content local while exposing text nodes for translation.
type HTML struct {
	Texts []string
	parts []htmlPart
}

// PrepareHTML preserves original tags, attributes, comments and code verbatim.
func PrepareHTML(source string) (HTML, error) {
	document := HTML{}
	tokenizer := nethtml.NewTokenizer(strings.NewReader(source))
	type element struct {
		name      string
		protected bool
	}
	var stack []element
	for {
		kind := tokenizer.Next()
		if kind == nethtml.ErrorToken {
			if tokenizer.Err() == io.EOF {
				return document, nil
			}
			return HTML{}, fmt.Errorf("read translation HTML: %w", tokenizer.Err())
		}
		raw := string(tokenizer.Raw())
		protected := len(stack) > 0 && stack[len(stack)-1].protected
		switch kind {
		case nethtml.TextToken:
			if !protected {
				document.addText(raw)
			} else {
				decoded := html.UnescapeString(raw)
				f, l := edgeRunes(strings.TrimSpace(decoded))
				document.parts = append(document.parts, htmlPart{kind: partText, raw: raw, index: -1, srcFirst: f, srcLast: l})
			}
		case nethtml.StartTagToken:
			token := tokenizer.Token()
			partKind := partOpenTag
			if isBlockBoundaryTag(token.Data) {
				partKind = partBlockTag
			}
			document.parts = append(document.parts, htmlPart{kind: partKind, raw: raw, index: -1})
			if slices.Contains([]string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"}, token.Data) {
				continue
			}
			protected = protected || slices.Contains([]string{"mx-reply", "code", "pre", "script", "style", "svg", "math", "textarea"}, token.Data)
			for _, attr := range token.Attr {
				if attr.Key == "data-mx-maths" || attr.Key == "translate" && strings.EqualFold(attr.Val, "no") ||
					attr.Key == "class" && slices.Contains(strings.Fields(attr.Val), "notranslate") ||
					token.Data == "a" && attr.Key == "href" && matrixLink(attr.Val) {
					protected = true
				}
			}
			stack = append(stack, element{name: token.Data, protected: protected})
		case nethtml.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			partKind := partOther
			if isBlockBoundaryTag(string(name)) {
				partKind = partBlockTag
			}
			document.parts = append(document.parts, htmlPart{kind: partKind, raw: raw, index: -1})
		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			partKind := partCloseTag
			if isBlockBoundaryTag(string(name)) {
				partKind = partBlockTag
			}
			document.parts = append(document.parts, htmlPart{kind: partKind, raw: raw, index: -1})
			for index := len(stack) - 1; index >= 0; index-- {
				if stack[index].name == string(name) {
					stack = stack[:index]
					break
				}
			}
		default:
			document.parts = append(document.parts, htmlPart{kind: partOther, raw: raw, index: -1})
		}
	}
}

func matrixLink(href string) bool {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil || u == nil {
		return false
	}
	return u.Scheme == "matrix" || mxlink.IsPermalinkURL(u)
}

var references = regexp.MustCompile(
	`[@#!]` + mxlink.LocalpartAndServer +
		`|` + xurls.Relaxed().String() +
		`|(?:^|[^A-Za-z0-9_])(?:@room\b|:[A-Za-z0-9_+-]*[A-Za-z_+-][A-Za-z0-9_+-]*:)`,
)

// scanProtectedTokens splits decoded plain text into translatable prose chunks
// and protected Matrix references, URLs, @room mentions, and :shortcode: tokens.
func scanProtectedTokens(text string, onPlain, onProtected func(string)) {
	start := 0
	for _, span := range references.FindAllStringIndex(text, -1) {
		tokStart, tokEnd := span[0], span[1]
		// Exclude the leading boundary character matched by the @room/:shortcode: branch.
		if tokStart < tokEnd && text[tokStart] != '@' && text[tokStart] != '#' && text[tokStart] != '!' && text[tokStart] != ':' {
			if next := text[tokStart+1]; next == '@' || next == ':' {
				tokStart++
			}
		}
		if tokStart > start {
			onPlain(text[start:tokStart])
		}
		onProtected(text[tokStart:tokEnd])
		start = tokEnd
	}
	if start < len(text) {
		onPlain(text[start:])
	}
}

func (document *HTML) addText(raw string) {
	decoded := html.UnescapeString(raw)
	scanProtectedTokens(decoded, func(plain string) {
		document.addNode(html.EscapeString(plain))
	}, func(tok string) {
		escaped := html.EscapeString(tok)
		f, l := edgeRunes(strings.TrimSpace(tok))
		document.parts = append(document.parts, htmlPart{kind: partText, raw: escaped, index: -1, srcFirst: f, srcLast: l})
	})
}

func (document *HTML) addNode(raw string) {
	if raw == "" {
		return
	}
	trimmed := strings.TrimSpace(raw)
	decoded := html.UnescapeString(trimmed)
	f, l := edgeRunes(decoded)
	if strings.IndexFunc(decoded, unicode.IsLetter) < 0 {
		document.parts = append(document.parts, htmlPart{kind: partText, raw: raw, index: -1, srcFirst: f, srcLast: l})
		return
	}
	before, after, _ := strings.Cut(raw, trimmed)
	document.parts = append(document.parts, htmlPart{kind: partText, index: len(document.Texts), before: before, after: after, srcFirst: f, srcLast: l})
	document.Texts = append(document.Texts, decoded)
}

// Restore rejects missing or extra text nodes before restoring escaped translations.
// When a source boundary involved a no-space script (such as CJK) across inline
// markup and both translated sides are space-delimited tokens, a single space
// is inserted outside the inline tags so words do not collide.
func (document HTML) Restore(texts []string) (string, error) {
	if len(texts) != len(document.Texts) {
		return "", fmt.Errorf("got %d translated HTML text nodes, want %d", len(texts), len(document.Texts))
	}
	var out []byte
	var prevSrcLast, prevDstLast rune
	prevHadSpace := true
	splitPos := 0

	for _, part := range document.parts {
		switch part.kind {
		case partBlockTag:
			out = append(out, part.raw...)
			prevSrcLast, prevDstLast = 0, 0
			prevHadSpace = true
			splitPos = len(out)
		case partCloseTag:
			out = append(out, part.raw...)
			// Keep splitPos right after closing inline tags so inserted spaces
			// sit outside </del>, </a>, </strong>, etc.
			splitPos = len(out)
		case partOpenTag:
			// Leave splitPos before opening inline tags so inserted spaces sit
			// before <a>, <strong>, <code>, etc.
			out = append(out, part.raw...)
		case partOther:
			out = append(out, part.raw...)
		case partText:
			var plainText string
			var rendered string
			if part.index < 0 {
				rendered = part.raw
				plainText = html.UnescapeString(part.raw)
			} else {
				rendered = part.before + html.EscapeString(texts[part.index]) + part.after
				plainText = part.before + texts[part.index] + part.after
			}
			if plainText != "" {
				firstOut, lastOut := edgeRunes(plainText)
				startsSpace := unicode.IsSpace(firstOut)
				endsSpace := unicode.IsSpace(lastOut)
				if !prevHadSpace && !startsSpace && needsBoundarySpace(prevSrcLast, part.srcFirst, prevDstLast, firstOut) {
					out = slices.Insert(out, splitPos, ' ')
				}
				if !endsSpace {
					prevSrcLast = part.srcLast
					prevDstLast = lastOut
					prevHadSpace = false
				} else {
					prevSrcLast, prevDstLast = 0, 0
					prevHadSpace = true
				}
			}
			out = append(out, rendered...)
			splitPos = len(out)
		}
	}
	return string(out), nil
}

func isBlockBoundaryTag(name string) bool {
	switch strings.ToLower(name) {
	case "p", "div", "br", "hr", "li", "ul", "ol", "blockquote", "pre",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"table", "thead", "tbody", "tfoot", "tr", "td", "th",
		"details", "summary", "mx-reply":
		return true
	}
	return false
}

func isNoSpaceScript(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

func endsSpaceDelimitedWord(r rune) bool {
	if isNoSpaceScript(r) {
		return false
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	switch r {
	case '.', ',', '!', '?', ';', ':', ')', ']', '}', '"', '\'', '%':
		return true
	}
	return false
}

func startsSpaceDelimitedWord(r rune) bool {
	if isNoSpaceScript(r) {
		return false
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	switch r {
	case '(', '[', '{', '"', '\'':
		return true
	}
	return false
}

func needsBoundarySpace(srcPrev, srcNext, dstPrev, dstNext rune) bool {
	if srcPrev == 0 || srcNext == 0 || dstPrev == 0 || dstNext == 0 {
		return false
	}
	if !isNoSpaceScript(srcPrev) && !isNoSpaceScript(srcNext) {
		return false
	}
	return endsSpaceDelimitedWord(dstPrev) && startsSpaceDelimitedWord(dstNext)
}

func edgeRunes(s string) (first, last rune) {
	if s == "" {
		return 0, 0
	}
	first, _ = utf8.DecodeRuneInString(s)
	last, _ = utf8.DecodeLastRuneInString(s)
	return first, last
}
