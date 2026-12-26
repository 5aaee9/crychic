// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mdmath is a goldmark extension for TeX formulas: $x$ within text,
// and $$x$$ on lines of its own.
//
// Dollar signs mostly mean money, so $x$ follows Pandoc: no space inside the
// signs, no other sign between them, and no Latin letter or digit around
// them. "$5 and $6" and "$HOME/$USER" stay text.
package mdmath

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"crychic/internal/mxhtml"
)

// Extension has goldmark read formulas and write them as Matrix HTML.
var Extension goldmark.Extender = extension{}

type extension struct{}

func (extension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithInlineParsers(util.Prioritized(inlineParser{}, 500)),
		// After fenced code (700) and before raw HTML (900).
		parser.WithBlockParsers(util.Prioritized(blockParser{}, 850)),
	)
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(nodeRenderer{}, 500)))
}

// Formula is a formula in Markdown source.
type Formula struct {
	// Start and Stop bound the formula in the source, with its dollar signs.
	Start, Stop int
	TeX         string
	Display     bool
}

// Find returns the formulas md, which has Extension, reads in source, in order.
func Find(md goldmark.Markdown, source string) []Formula {
	src := []byte(source)
	if !bytes.Contains(src, dollar) {
		return nil
	}
	var out []Formula
	// The walker returns no error, so Walk does not either.
	_ = ast.Walk(md.Parser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n := n.(type) {
			case *inline:
				out = append(out, Formula{Start: n.start, Stop: n.stop, TeX: n.tex(src)})
			case *block:
				out = append(out, Formula{Start: n.start, Stop: n.stop, TeX: n.tex(src), Display: true})
			}
		}
		return ast.WalkContinue, nil
	})
	return out
}

var dollar = []byte{'$'}

// countDollars returns how many dollar signs s starts with.
func countDollars(s []byte) int { return len(s) - len(bytes.TrimLeft(s, "$")) }

// closing returns where the n dollar signs that end a formula start in s, or
// -1. Those of \$ do not count, and neither do single ones in a $$ formula,
// such as those in \text{for $x$}.
func closing(s []byte, n int) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '$':
			run := countDollars(s[i:])
			if run == n {
				return i
			}
			if n == 1 {
				return -1
			}
			i += run - 1
		}
	}
	return -1
}

func trimTeX(tex []byte) string { return string(bytes.TrimSpace(tex)) }

var (
	kindInline = ast.NewNodeKind("Formula")
	kindBlock  = ast.NewNodeKind("FormulaBlock")
)

type inline struct {
	ast.BaseInline
	start, stop int
	content     text.Segment
}

func (n *inline) Kind() ast.NodeKind            { return kindInline }
func (n *inline) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }
func (n *inline) tex(source []byte) string      { return trimTeX(n.content.Value(source)) }

// AsFormula returns n's TeX source and display mode if n is a formula node
// produced by Extension.
func AsFormula(n ast.Node, source []byte) (tex string, display bool, ok bool) {
	switch f := n.(type) {
	case *inline:
		return f.tex(source), false, true
	case *block:
		return f.tex(source), true, true
	default:
		return "", false, false
	}
}

type inlineParser struct{}

func (inlineParser) Trigger() []byte { return dollar }

func (inlineParser) Parse(_ ast.Node, reader text.Reader, _ parser.Context) ast.Node {
	if joinsDollar(reader.PrecendingCharacter()) {
		return nil
	}
	line, segment := reader.PeekLine()
	n := countDollars(line)
	if n > 2 {
		return nil
	}
	length := closing(line[n:], n)
	if length < 0 {
		return nil
	}
	content, rest := line[n:n+length], line[2*n+length:]
	trimmed := bytes.TrimSpace(content)
	if len(trimmed) == 0 || n == 1 && len(trimmed) < len(content) || len(rest) > 0 && joinsDollar(rune(rest[0])) {
		return nil
	}
	start := segment.Start - segment.Padding
	reader.Advance(2*n + length)
	return &inline{start: start, stop: start + 2*n + length, content: text.NewSegment(start+n, start+n+length)}
}

// joinsDollar reports whether r next to a dollar sign makes it an amount or a
// variable. Scripts that do not space words may have a formula next to a letter.
func joinsDollar(r rune) bool {
	return r == '$' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
}

// block has the lines of its formula, without those of only dollar signs.
type block struct {
	ast.BaseBlock
	start, stop int
	closed      bool
	typed       *text.Segments
}

func (n *block) Kind() ast.NodeKind            { return kindBlock }
func (n *block) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }
func (n *block) IsRaw() bool                   { return true }
func (n *block) tex(source []byte) string      { return trimTeX(n.Lines().Value(source)) }

// read adds line, which is at offset in the source, up to the dollar signs
// that end n if it has them.
func (n *block) read(line []byte, offset int) {
	content := line
	if end := closing(line, 2); end >= 0 {
		content, n.stop, n.closed = line[:end], offset+end+2, true
	}
	if !util.IsBlank(content) {
		n.Lines().Append(text.NewSegment(offset, offset+len(content)))
	}
}

type blockParser struct{}

func (blockParser) Trigger() []byte             { return dollar }
func (blockParser) CanInterruptParagraph() bool { return true }
func (blockParser) CanAcceptIndentedLine() bool { return false }

func (blockParser) Open(_ ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, segment := reader.PeekLine()
	pos := pc.BlockOffset()
	if pos < 0 || countDollars(line[pos:]) != 2 || !closes(line[pos+2:], reader.Source()[segment.Stop:]) {
		return nil, parser.NoChildren
	}
	start := segment.Start - segment.Padding + pos
	n := &block{start: start, typed: text.NewSegments()}
	n.typed.Append(text.NewSegment(start, segment.Stop))
	n.read(line[pos+2:], start+2)
	reader.AdvanceToEOL()
	return n, parser.NoChildren
}

func (blockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	n, ok := node.(*block)
	if !ok || n.closed {
		return parser.Close
	}
	line, segment := reader.PeekLine()
	n.typed.Append(segment)
	n.read(line, segment.Start-segment.Padding)
	reader.AdvanceToEOL()
	if n.closed {
		return parser.Close
	}
	return parser.Continue | parser.NoChildren
}

// Close turns a formula whose quote or list item ended before it did back into
// the text it was typed as.
func (blockParser) Close(node ast.Node, reader text.Reader, pc parser.Context) {
	n, ok := node.(*block)
	if !ok || n.closed {
		return
	}
	p := ast.NewParagraph()
	p.SetLines(n.typed)
	n.Parent().ReplaceChild(n.Parent(), n, p)
	parser.NewParagraphParser().Close(p, reader, pc)
}

// closes reports whether a formula whose first line goes on with first, and
// the source after that with rest, ends at the end of a line, has something in
// it and has no blank line. The lines of rest may still have the markers of a
// quote around the formula.
func closes(first, rest []byte) bool {
	if end := closing(first, 2); end >= 0 {
		return util.IsBlank(first[end+2:]) && !util.IsBlank(first[:end])
	}
	hasContent := !util.IsBlank(first)
	for len(rest) > 0 {
		var line []byte
		line, rest = cutLine(rest)
		if end := closing(line, 2); end >= 0 {
			return util.IsBlank(line[end+2:]) && (hasContent || !isBlankQuoted(line[:end]))
		}
		if isBlankQuoted(line) {
			return false
		}
		hasContent = true
	}
	return false
}

func cutLine(s []byte) (line, rest []byte) {
	if i := bytes.IndexByte(s, '\n'); i >= 0 {
		return s[:i+1], s[i+1:]
	}
	return s, nil
}

func isBlankQuoted(line []byte) bool { return len(bytes.Trim(line, "> \t\r\n")) == 0 }

type nodeRenderer struct{}

func (nodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindInline, renderFormula)
	reg.Register(kindBlock, renderFormula)
}

func renderFormula(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	var err error
	switch n := node.(type) {
	case *inline:
		_, err = w.WriteString(mxhtml.Formula(n.tex(source), false))
	case *block:
		_, err = w.WriteString(mxhtml.Formula(n.tex(source), true) + "\n")
	}
	return ast.WalkSkipChildren, err
}
