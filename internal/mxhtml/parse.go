// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxhtml reads and writes the HTML of Matrix messages.
package mxhtml

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base/textview"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	mathsAttr   = "data-mx-maths"
	spoilerAttr = "data-mx-spoiler"
)

// Parse reads a formatted body as textview.ParseHTML does, with its
// data-mx-maths elements as textview.Math.
func Parse(source string) textview.Document {
	return textview.ParseHTML(annotateMaths(source))
}

// Formula writes a formula, within text or on lines of its own, with its TeX
// as code for clients that do not typeset it.
func Formula(tex string, display bool) string {
	tag := "span"
	if display {
		tag = "div"
	}
	tex = html.EscapeString(tex)
	return fmt.Sprintf(`<%[1]s %[2]s="%[3]s"><code>%[4]s</code></%[1]s>`, tag, mathsAttr, tex, strings.ReplaceAll(tex, "\n", "<br/>"))
}

// annotateMaths writes the formulas of source as MathML with a TeX
// annotation, which textview.ParseHTML reads. When a <span> carries both
// data-mx-spoiler and data-mx-maths, the outer spoiler span is preserved
// around the <math> element.
func annotateMaths(source string) string {
	if !strings.Contains(strings.ToLower(source), mathsAttr) {
		return source
	}
	nodes, err := html.ParseFragment(strings.NewReader(source), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return source
	}
	var out strings.Builder
	for _, n := range nodes {
		annotateNode(n)
		if err := html.Render(&out, n); err != nil {
			return source
		}
	}
	return out.String()
}

func annotateNode(n *html.Node) {
	if tex := texOf(n); tex != "" {
		var attrs []html.Attribute
		if n.DataAtom == atom.Div {
			attrs = []html.Attribute{{Key: "display", Val: "block"}}
		}
		annotation := &html.Node{
			Type: html.ElementNode,
			Data: "annotation",
			Attr: []html.Attribute{{Key: "encoding", Val: "application/x-tex"}},
		}
		annotation.AppendChild(&html.Node{Type: html.TextNode, Data: tex})
		for n.FirstChild != nil {
			n.RemoveChild(n.FirstChild)
		}
		if n.DataAtom == atom.Span && hasAttr(n, spoilerAttr) {
			kept := n.Attr[:0]
			for _, a := range n.Attr {
				if a.Namespace == "" && a.Key == mathsAttr {
					continue
				}
				kept = append(kept, a)
			}
			n.Attr = kept
			mathNode := &html.Node{Type: html.ElementNode, Data: "math", DataAtom: atom.Math, Attr: attrs}
			mathNode.AppendChild(annotation)
			n.AppendChild(mathNode)
			return
		}
		n.Data, n.DataAtom, n.Attr = "math", atom.Math, attrs
		n.AppendChild(annotation)
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		annotateNode(c)
	}
}

// texOf returns the formula of a data-mx-maths element, "" for any other
// node and for an element whose formula is blank, which shows its fallback.
func texOf(n *html.Node) string {
	if n.Type != html.ElementNode || n.DataAtom != atom.Span && n.DataAtom != atom.Div {
		return ""
	}
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == mathsAttr {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return true
		}
	}
	return false
}
