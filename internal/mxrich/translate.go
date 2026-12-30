// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"mvdan.cc/xurls/v2"

	"crychic/internal/matrix/mxlink"
	"crychic/internal/mdmath"
)

var (
	translationURLRe         = xurls.Relaxed()
	translationPlaceholderRe = regexp.MustCompile("(?i)CRYCHICTOKEN[0-9]+XZ*")
)

// ProtectedTranslation holds a Draft prepared for machine translation.
// Formatted Rich Text drafts route through Matrix HTML (IsHTML() == true) so
// they share the single HTML translation pipeline in internal/translation.
// Unformatted Rich Text drafts and raw Markdown drafts use plain-text
// placeholder masking so literal syntax and Markdown formatting stay intact.
type ProtectedTranslation struct {
	source    Draft
	segments  []string
	richHTML  *richHTMLTranslationPlan
	richPlain *richPlainTranslationPlan
	md        *markdownTranslationPlan
}

// Segments returns the translatable segments to send to a provider.
func (p ProtectedTranslation) Segments() []string {
	return p.segments
}

// HasTranslatableText reports whether any segment contains translatable prose.
func (p ProtectedTranslation) HasTranslatableText() bool {
	return len(p.segments) > 0
}

// IsHTML reports whether Segments() contains Matrix HTML to be translated with
// translation.TextHTML rather than plain text.
func (p ProtectedTranslation) IsHTML() bool {
	return p.richHTML != nil
}

// Restore rebuilds an immutable Draft from translated segments. If the segment
// count does not match Segments(), the original Draft is returned unchanged.
func (p ProtectedTranslation) Restore(translated []string) Draft {
	if len(p.segments) == 0 || len(translated) != len(p.segments) {
		return p.source
	}
	if p.richHTML != nil {
		return p.richHTML.restore(p.source, translated)
	}
	if p.richPlain != nil {
		return p.richPlain.restore(p.source, translated)
	}
	if p.md != nil {
		return p.md.restore(translated)
	}
	return p.source
}

// PrepareTranslation prepares d for machine translation while keeping
// non-translatable structure, leading // escapes, and protected tokens intact.
func (d Draft) PrepareTranslation() ProtectedTranslation {
	if d.IsBlank() {
		return ProtectedTranslation{source: d}
	}
	if d.Doc != nil {
		return prepareRichTranslation(d)
	}
	return prepareMarkdownTranslation(d)
}

type placeholderGen struct {
	source string
	next   int
}

func (g *placeholderGen) alloc() string {
	tok := fmt.Sprintf("CRYCHICTOKEN%dX", g.next)
	for strings.Contains(g.source, tok) {
		tok += "Z"
	}
	g.next++
	return tok
}

// maskProseTokens scans plain prose for bare Matrix refs, URLs, and :shortcode:
// tokens, emitting placeholders via emitProtected and writing translatable text
// to dst. It reports whether any Unicode letter appeared in the prose.
func maskProseTokens(prose string, dst *strings.Builder, emitProtected func(raw string)) bool {
	urlSpans := translationURLRe.FindAllStringIndex(prose, -1)
	urlIdx := 0
	n := len(prose)
	hasLetters := false
	for i := 0; i < n; {
		for urlIdx < len(urlSpans) && urlSpans[urlIdx][1] <= i {
			urlIdx++
		}
		if i == 0 || mxlink.IsBoundaryBefore(prose[i-1]) {
			if isRoomMentionAt(prose[i:]) {
				emitProtected("@room")
				i += len("@room")
				continue
			}
			if seg, ok := mxlink.BareRefAt(prose[i:]); ok {
				emitProtected(seg.Text)
				i += len(seg.Text)
				continue
			}
			if prose[i] == '!' {
				if raw := mxlink.RoomIDAt(prose[i:]); raw != "" {
					emitProtected(raw)
					i += len(raw)
					continue
				}
			}
		}
		if urlIdx < len(urlSpans) && urlSpans[urlIdx][0] == i && (i == 0 || !isASCIIAlphaNum(prose[i-1])) {
			if raw := trimUnmatchedParens(prose[i:urlSpans[urlIdx][1]]); raw != "" {
				emitProtected(raw)
				i += len(raw)
				continue
			}
		}
		if prose[i] == ':' && (i == 0 || !isASCIIAlphaNum(prose[i-1])) {
			if end := shortcodeEnd(prose, i); end > 0 && hasShortcodeMarker(prose[i+1:end]) {
				emitProtected(prose[i : end+1])
				i = end + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(prose[i:])
		if unicode.IsLetter(r) {
			hasLetters = true
		}
		if dst != nil {
			dst.WriteString(prose[i : i+size])
		}
		i += size
	}
	return hasLetters
}

func isASCIIAlphaNum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func trimUnmatchedParens(raw string) string {
	for strings.HasSuffix(raw, ")") && strings.Count(raw, "(") < strings.Count(raw, ")") {
		raw = raw[:len(raw)-1]
	}
	return raw
}

func hasShortcodeMarker(sc string) bool {
	for i := range len(sc) {
		b := sc[i]
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' || b == '+' || b == '-' {
			return true
		}
	}
	return false
}

// --- Rich Text translation plans (shared Matrix HTML + plain fallback) ---

type richHTMLTranslationPlan struct {
	schema      *richeditor.Schema
	slashPrefix string
	slashMarks  []*richeditor.Mark
}

type richPlainTranslationPlan struct {
	schema       *richeditor.Schema
	slashPrefix  string
	replacements map[string]string
}

func prepareRichTranslation(d Draft) ProtectedTranslation {
	doc := d.Doc
	if doc == nil || doc.Type == nil || doc.Type.Schema == nil {
		return ProtectedTranslation{source: d}
	}
	trimmedDoc, slashPrefix, slashMarks := stripLeadingSlashEscape(doc)
	if !docHasTranslatableText(trimmedDoc) {
		return ProtectedTranslation{source: d}
	}

	enc := EncodeMatrix(trimmedDoc, EncodeOptions{})
	if enc.FormattedBody != "" {
		return ProtectedTranslation{
			source:   d,
			segments: []string{enc.FormattedBody},
			richHTML: &richHTMLTranslationPlan{
				schema:      doc.Type.Schema,
				slashPrefix: slashPrefix,
				slashMarks:  slashMarks,
			},
		}
	}

	body := enc.Body
	if strings.TrimSpace(body) == "" {
		return ProtectedTranslation{source: d}
	}
	gen := &placeholderGen{source: body}
	replacements := make(map[string]string)
	var masked strings.Builder
	masked.Grow(len(body) + 16)
	hasLetters := maskProseTokens(body, &masked, func(raw string) {
		tok := gen.alloc()
		replacements[strings.ToLower(tok)] = raw
		masked.WriteString(tok)
	})
	if !hasLetters {
		return ProtectedTranslation{source: d}
	}
	return ProtectedTranslation{
		source:   d,
		segments: []string{masked.String()},
		richPlain: &richPlainTranslationPlan{
			schema:       doc.Type.Schema,
			slashPrefix:  slashPrefix,
			replacements: replacements,
		},
	}
}

func docHasTranslatableText(doc *richeditor.Node) bool {
	if doc == nil || doc.Type == nil {
		return false
	}
	if doc.Type.Spec.Code {
		return false
	}
	switch doc.Type.Name {
	case NodeMathBlock, "horizontalRule":
		return false
	}
	if doc.IsText() {
		if findMark(doc.Marks, "code") != nil {
			return false
		}
		return maskProseTokens(doc.Text, nil, func(string) {})
	}
	for _, child := range doc.Content.Content {
		if docHasTranslatableText(child) {
			return true
		}
	}
	return false
}

// stripLeadingSlashEscape removes a leading // command-escape prefix from the
// first paragraph of doc so the translator never alters or reorders it.
func stripLeadingSlashEscape(doc *richeditor.Node) (*richeditor.Node, string, []*richeditor.Mark) {
	if doc == nil || doc.Type == nil || doc.Type.Schema == nil || doc.ChildCount() == 0 {
		return doc, "", nil
	}
	first := doc.Child(0)
	if first == nil || first.Type == nil || first.Type.Name != "paragraph" || first.ChildCount() == 0 {
		return doc, "", nil
	}
	lead := first.Child(0)
	if lead == nil || !lead.IsText() || findMark(lead.Marks, "code") != nil {
		return doc, "", nil
	}
	trimmed := strings.TrimLeft(lead.Text, " \t")
	if !strings.HasPrefix(trimmed, "//") {
		return doc, "", nil
	}
	prefixLen := len(lead.Text) - len(trimmed) + 2
	// Keep any single space right after // with the prefix so "// hello" -> "hello".
	if prefixLen < len(lead.Text) && (lead.Text[prefixLen] == ' ' || lead.Text[prefixLen] == '\t') {
		prefixLen++
	}
	prefix := lead.Text[:prefixLen]
	rest := lead.Text[prefixLen:]

	children := make([]*richeditor.Node, 0, first.ChildCount())
	if rest != "" {
		children = append(children, doc.Type.Schema.Text(rest, lead.Marks...))
	}
	children = append(children, first.Content.Content[1:]...)
	newFirst := first.Type.Create(first.Attrs, richeditor.FragmentFrom(children...), first.Marks)
	if newFirst == nil {
		return doc, "", nil
	}
	blocks := make([]*richeditor.Node, doc.ChildCount())
	copy(blocks, doc.Content.Content)
	blocks[0] = newFirst
	rebuilt := doc.Type.Create(doc.Attrs, richeditor.FragmentFrom(blocks...), doc.Marks)
	if rebuilt == nil {
		return doc, "", nil
	}
	return rebuilt, prefix, lead.Marks
}

func prependLeadingSlashEscape(doc *richeditor.Node, prefix string, marks []*richeditor.Mark) *richeditor.Node {
	if doc == nil || prefix == "" || doc.Type == nil || doc.Type.Schema == nil || doc.ChildCount() == 0 {
		return doc
	}
	first := doc.Child(0)
	if first == nil || first.Type == nil || !first.IsTextblock() {
		return doc
	}
	prefixNode := doc.Type.Schema.Text(prefix, marks...)
	children := make([]*richeditor.Node, 0, first.ChildCount()+1)
	children = append(children, prefixNode)
	children = append(children, first.Content.Content...)
	newFirst := first.Type.Create(first.Attrs, richeditor.FragmentFrom(children...), first.Marks)
	if newFirst == nil {
		return doc
	}
	blocks := make([]*richeditor.Node, doc.ChildCount())
	copy(blocks, doc.Content.Content)
	blocks[0] = newFirst
	if rebuilt := doc.Type.Create(doc.Attrs, richeditor.FragmentFrom(blocks...), doc.Marks); rebuilt != nil {
		return rebuilt
	}
	return doc
}

func (p *richHTMLTranslationPlan) restore(source Draft, translated []string) Draft {
	rebuilt, err := DecodeMatrix(p.schema, "", translated[0])
	if err != nil || rebuilt == nil {
		return source
	}
	rebuilt = prependLeadingSlashEscape(rebuilt, p.slashPrefix, p.slashMarks)
	return RichDraft(rebuilt)
}

func (p *richPlainTranslationPlan) restore(source Draft, translated []string) Draft {
	out := restorePlaceholders(translated[0], p.replacements)
	rebuilt, err := DecodeMatrix(p.schema, p.slashPrefix+out, "")
	if err != nil || rebuilt == nil {
		return source
	}
	return RichDraft(rebuilt)
}

func restorePlaceholders(out string, replacements map[string]string) string {
	if len(replacements) == 0 || out == "" {
		return out
	}
	return translationPlaceholderRe.ReplaceAllStringFunc(out, func(match string) string {
		if orig, ok := replacements[strings.ToLower(match)]; ok {
			return orig
		}
		return match
	})
}

// --- Markdown translation plan (Goldmark byte-offset driven) ---

type markdownTranslationPlan struct {
	prefix       string
	replacements map[string]string
}

func prepareMarkdownTranslation(d Draft) ProtectedTranslation {
	md := d.Markdown
	leadLen := len(md) - len(strings.TrimLeft(md, " \t\r\n"))
	prefix := md[:leadLen]
	body := md[leadLen:]
	if strings.HasPrefix(body, "//") {
		prefix += "//"
		body = body[2:]
	}
	if strings.TrimSpace(body) == "" {
		return ProtectedTranslation{source: d}
	}

	gen := &placeholderGen{source: body}
	replacements := make(map[string]string)
	var masked strings.Builder
	masked.Grow(len(body) + 32)
	emitProtected := func(raw string) {
		if raw == "" {
			return
		}
		tok := gen.alloc()
		replacements[strings.ToLower(tok)] = raw
		masked.WriteString(tok)
	}

	src := []byte(body)
	root := matrixMarkdownParser.Parser().Parse(text.NewReader(src))

	pos := 0
	sawProtected := false
	exitingLink := false
	hasLetters := false

	flushGap := func(end int) {
		if end <= pos {
			sawProtected = false
			exitingLink = false
			return
		}
		gap := body[pos:end]
		if exitingLink && strings.HasPrefix(gap, "](") {
			if closeParen := findLinkCloseParen(gap[2:]); closeParen >= 0 {
				masked.WriteString("](")
				emitProtected(gap[2 : 2+closeParen])
				masked.WriteByte(')')
				pos += 2 + closeParen + 1
				exitingLink = false
				// Handle any trailing gap between ')' and end.
				if end > pos {
					rest := body[pos:end]
					if sawProtected {
						writeMaskedTrimmed(rest, &masked, emitProtected)
					} else {
						masked.WriteString(rest)
					}
					pos = end
				}
				sawProtected = false
				return
			}
		}
		if sawProtected {
			writeMaskedTrimmed(gap, &masked, emitProtected)
		} else {
			masked.WriteString(gap)
		}
		pos = end
		sawProtected = false
		exitingLink = false
	}

	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if lnk, ok := n.(*ast.Link); ok {
				dest := strings.TrimSpace(unescapeMarkdown(lnk.Destination))
				if _, isMatrix := mxlink.Parse(dest); !isMatrix {
					exitingLink = true
				}
			}
			return ast.WalkContinue, nil
		}
		if _, _, isFormula := mdmath.AsFormula(n, src); isFormula {
			sawProtected = true
			return ast.WalkSkipChildren, nil
		}
		switch v := n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.CodeSpan, *ast.HTMLBlock, *ast.RawHTML, *ast.AutoLink, *ast.Image:
			sawProtected = true
			return ast.WalkSkipChildren, nil
		case *mdMatrixTokenNode:
			seg := v.segment
			tok := body[seg.Start:seg.Stop]
			if len(tok) > 2 && tok[0] == ':' && tok[len(tok)-1] == ':' &&
				(!hasShortcodeMarker(tok[1:len(tok)-1]) || (seg.Start > 0 && isASCIIAlphaNum(body[seg.Start-1]))) {
				if seg.Start >= pos {
					flushGap(seg.Start)
					masked.WriteString(tok)
					pos = seg.Stop
				}
				return ast.WalkSkipChildren, nil
			}
			sawProtected = true
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			dest := strings.TrimSpace(unescapeMarkdown(v.Destination))
			if _, isMatrix := mxlink.Parse(dest); isMatrix {
				sawProtected = true
				return ast.WalkSkipChildren, nil
			}
		case *ast.Text:
			seg := v.Segment
			if seg.Start < pos {
				return ast.WalkContinue, nil
			}
			flushGap(seg.Start)
			if maskProseTokens(body[seg.Start:seg.Stop], &masked, emitProtected) {
				hasLetters = true
			}
			pos = seg.Stop
		}
		return ast.WalkContinue, nil
	})
	flushGap(len(body))

	if !hasLetters {
		return ProtectedTranslation{source: d}
	}
	return ProtectedTranslation{
		source:   d,
		segments: []string{masked.String()},
		md: &markdownTranslationPlan{
			prefix:       prefix,
			replacements: replacements,
		},
	}
}

func writeMaskedTrimmed(gap string, dst *strings.Builder, emitProtected func(string)) {
	leadLen := len(gap) - len(strings.TrimLeft(gap, " \t\r\n"))
	trimmed := gap[leadLen:]
	trailLen := len(trimmed) - len(strings.TrimRight(trimmed, " \t\r\n"))
	core := trimmed[:len(trimmed)-trailLen]
	dst.WriteString(gap[:leadLen])
	if core != "" {
		emitProtected(core)
	}
	dst.WriteString(trimmed[len(trimmed)-trailLen:])
}

func findLinkCloseParen(s string) int {
	depth := 1
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func (p *markdownTranslationPlan) restore(translated []string) Draft {
	return MarkdownDraft(p.prefix + restorePlaceholders(translated[0], p.replacements))
}
