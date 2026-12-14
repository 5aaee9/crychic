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

	nethtml "golang.org/x/net/html"
	"mvdan.cc/xurls/v2"

	"crychic/internal/matrix/mxlink"
)

type htmlPart struct {
	raw    string
	index  int
	before string
	after  string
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
		if kind == nethtml.TextToken && !protected {
			document.addText(raw)
		} else {
			document.parts = append(document.parts, htmlPart{raw: raw, index: -1})
		}
		switch kind {
		case nethtml.StartTagToken:
			token := tokenizer.Token()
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
		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			for index := len(stack) - 1; index >= 0; index-- {
				if stack[index].name == string(name) {
					stack = stack[:index]
					break
				}
			}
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

var references = regexp.MustCompile("[@#!]" + mxlink.LocalpartAndServer + "|" + xurls.Relaxed().String())

func (document *HTML) addText(raw string) {
	start := 0
	for _, span := range references.FindAllStringIndex(raw, -1) {
		document.addNode(raw[start:span[0]])
		document.parts = append(document.parts, htmlPart{raw: raw[span[0]:span[1]], index: -1})
		start = span[1]
	}
	document.addNode(raw[start:])
}

func (document *HTML) addNode(raw string) {
	if raw == "" {
		return
	}
	trimmed := strings.TrimSpace(raw)
	decoded := html.UnescapeString(trimmed)
	if strings.IndexFunc(decoded, unicode.IsLetter) < 0 {
		document.parts = append(document.parts, htmlPart{raw: raw, index: -1})
		return
	}
	before, after, _ := strings.Cut(raw, trimmed)
	document.parts = append(document.parts, htmlPart{index: len(document.Texts), before: before, after: after})
	document.Texts = append(document.Texts, decoded)
}

// Restore rejects missing or extra text nodes before restoring escaped translations.
func (document HTML) Restore(texts []string) (string, error) {
	if len(texts) != len(document.Texts) {
		return "", fmt.Errorf("got %d translated HTML text nodes, want %d", len(texts), len(document.Texts))
	}
	var restored strings.Builder
	for _, part := range document.parts {
		if part.index < 0 {
			restored.WriteString(part.raw)
		} else {
			restored.WriteString(part.before)
			restored.WriteString(html.EscapeString(texts[part.index]))
			restored.WriteString(part.after)
		}
	}
	return restored.String(), nil
}
