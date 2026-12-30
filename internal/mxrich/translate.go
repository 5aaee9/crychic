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
// Non-translatable atoms, code blocks/spans, math formulas, Matrix mentions,
// URLs, and shortcodes are kept local (as AST nodes for Rich Text drafts or
// exact Goldmark byte spans for Markdown drafts), exposing only translatable
// plain-text segments.
type ProtectedTranslation struct {
	source   Draft
	segments []string
	rich     *richTranslationPlan
	md       *markdownTranslationPlan
}

// Segments returns the translatable plain-text segments to send to a provider.
func (p ProtectedTranslation) Segments() []string {
	return p.segments
}

// HasTranslatableText reports whether any segment contains translatable prose.
func (p ProtectedTranslation) HasTranslatableText() bool {
	return len(p.segments) > 0
}

// Restore rebuilds an immutable Draft from translated segments. If the segment
// count does not match Segments(), the original Draft is returned unchanged.
func (p ProtectedTranslation) Restore(translated []string) Draft {
	if len(p.segments) == 0 || len(translated) != len(p.segments) {
		return p.source
	}
	if p.rich != nil {
		return p.rich.restore(translated)
	}
	if p.md != nil {
		return p.md.restore(translated)
	}
	return p.source
}

// PrepareTranslation extracts translatable prose segments from d while keeping
// all non-translatable structure protected locally.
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
		dst.WriteString(prose[i : i+size])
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

// needsBoundarySpace reports whether a missing space between two adjacent
// inline runs (with no whitespace in the source) should be inserted after
// translation: only when at least one side of the source boundary used a
// no-space script (such as CJK) and both sides of the translated boundary are
// space-delimited tokens.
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

func nodesEdgeText(nodes []*richeditor.Node) string {
	var b strings.Builder
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if n.IsText() {
			b.WriteString(n.Text)
		} else if n.Type != nil && n.Type.Spec.LeafText != nil {
			b.WriteString(n.Type.Spec.LeafText(n))
		}
	}
	return b.String()
}

// --- Rich Text AST translation plan ---

type richPlaceholder struct {
	node    *richeditor.Node
	rawText string
}

type richBlockSlot struct {
	// If literal != nil, the inline run is kept verbatim.
	literal []*richeditor.Node
	// breakBoundary is true for hardBreak / leading // slots that never take an inserted space.
	breakBoundary bool
	// Source edge runes (trimmed of leading/trailing spaces) for CJK->Latin spacing.
	srcFirst rune
	srcLast  rune
	// Otherwise segIdx indexes into translated[], wrapped by leadWS/trailWS and marks.
	segIdx  int
	leadWS  string
	trailWS string
	marks   []*richeditor.Mark
}

type richTranslationPlan struct {
	doc          *richeditor.Node
	schema       *richeditor.Schema
	placeholders map[string]richPlaceholder
	// blockSlots maps pointer identity of translated textblocks to their slots.
	blockSlots map[*richeditor.Node][]richBlockSlot
}

func prepareRichTranslation(d Draft) ProtectedTranslation {
	doc := d.Doc
	if doc == nil || doc.Type == nil || doc.Type.Schema == nil {
		return ProtectedTranslation{source: d}
	}
	gen := &placeholderGen{source: EncodePlainText(doc)}
	plan := &richTranslationPlan{
		doc:          doc,
		schema:       doc.Type.Schema,
		placeholders: make(map[string]richPlaceholder),
		blockSlots:   make(map[*richeditor.Node][]richBlockSlot),
	}
	var segments []string
	slashChecked := false

	emitNode := func(n *richeditor.Node) string {
		tok := gen.alloc()
		plan.placeholders[strings.ToLower(tok)] = richPlaceholder{node: n}
		return tok
	}
	emitRaw := func(raw string) string {
		tok := gen.alloc()
		plan.placeholders[strings.ToLower(tok)] = richPlaceholder{rawText: raw}
		return tok
	}

	var walk func(n *richeditor.Node)
	walk = func(n *richeditor.Node) {
		if n == nil || n.Type == nil {
			return
		}
		if n.Type.Spec.Code {
			return
		}
		switch n.Type.Name {
		case NodeMathBlock, "horizontalRule":
			return
		}
		if n.IsTextblock() {
			var slots []richBlockSlot
			children := n.Content.Content
			startIdx := 0
			// Preserve a leading // command-escape prefix on the first paragraph
			// so translated text never turns into a slash command.
			if !slashChecked {
				slashChecked = true
				if n.Type.Name == "paragraph" && len(children) > 0 && children[0].IsText() && !isProtectedInlineNode(children[0]) {
					txt := children[0].Text
					trimmed := strings.TrimLeft(txt, " \t")
					if strings.HasPrefix(trimmed, "//") {
						prefixLen := len(txt) - len(trimmed) + 2
						slots = append(slots, richBlockSlot{
							literal:       []*richeditor.Node{plan.schema.Text(txt[:prefixLen], children[0].Marks...)},
							breakBoundary: true,
						})
						if rest := txt[prefixLen:]; rest != "" {
							cp := make([]*richeditor.Node, len(children))
							copy(cp, children)
							cp[0] = plan.schema.Text(rest, children[0].Marks...)
							children = cp
						} else {
							startIdx = 1
						}
					}
				}
			}

			var runNodes []*richeditor.Node
			var runMarks []*richeditor.Mark
			hasRunMarks := false
			var masked strings.Builder
			hasLetters := false

			flushRun := func() {
				if len(runNodes) == 0 {
					return
				}
				srcText := nodesEdgeText(runNodes)
				srcFirst, srcLast := edgeRunes(strings.Trim(srcText, " \t"))
				if !hasLetters {
					slots = append(slots, richBlockSlot{
						literal:  runNodes,
						srcFirst: srcFirst,
						srcLast:  srcLast,
					})
				} else {
					rawMasked := masked.String()
					leadLen := len(rawMasked) - len(strings.TrimLeft(rawMasked, " \t"))
					trimmed := rawMasked[leadLen:]
					trailLen := len(trimmed) - len(strings.TrimRight(trimmed, " \t"))
					coreText := trimmed[:len(trimmed)-trailLen]
					slots = append(slots, richBlockSlot{
						segIdx:   len(segments),
						leadWS:   rawMasked[:leadLen],
						trailWS:  trimmed[len(trimmed)-trailLen:],
						marks:    runMarks,
						srcFirst: srcFirst,
						srcLast:  srcLast,
					})
					segments = append(segments, coreText)
				}
				runNodes = nil
				runMarks = nil
				hasRunMarks = false
				masked.Reset()
				hasLetters = false
			}

			for i := startIdx; i < len(children); i++ {
				c := children[i]
				if c.Type != nil && c.Type.Name == "hardBreak" {
					flushRun()
					slots = append(slots, richBlockSlot{
						literal:       []*richeditor.Node{c},
						breakBoundary: true,
					})
					continue
				}
				outer := outerTranslationMarks(c)
				if hasRunMarks && !marksEqual(runMarks, outer) {
					flushRun()
				}
				if !hasRunMarks {
					runMarks = outer
					hasRunMarks = true
				}
				runNodes = append(runNodes, c)
				if isProtectedInlineNode(c) {
					masked.WriteString(emitNode(c))
					continue
				}
				if c.IsText() {
					if maskProseTokens(c.Text, &masked, func(raw string) {
						masked.WriteString(emitRaw(raw))
					}) {
						hasLetters = true
					}
				}
			}
			flushRun()
			if len(slots) > 0 {
				plan.blockSlots[n] = slots
			}
			return
		}
		for _, child := range n.Content.Content {
			walk(child)
		}
	}
	walk(doc)
	if len(segments) == 0 {
		return ProtectedTranslation{source: d}
	}
	return ProtectedTranslation{
		source:   d,
		segments: segments,
		rich:     plan,
	}
}

func isProtectedInlineNode(n *richeditor.Node) bool {
	if n == nil {
		return false
	}
	if !n.IsText() {
		return n.Type == nil || n.Type.Name != "hardBreak"
	}
	return findMark(n.Marks, "code") != nil
}

func outerTranslationMarks(n *richeditor.Node) []*richeditor.Mark {
	if n == nil || len(n.Marks) == 0 {
		return nil
	}
	var out []*richeditor.Mark
	for _, mk := range n.Marks {
		if mk.Type != nil && mk.Type.Name == "code" {
			continue
		}
		out = append(out, mk)
	}
	return out
}

func marksEqual(a, b []*richeditor.Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !markEq(a[i], b[i]) {
			return false
		}
	}
	return true
}

func (p *richTranslationPlan) restore(translated []string) Draft {
	var rebuild func(n *richeditor.Node) *richeditor.Node
	rebuild = func(n *richeditor.Node) *richeditor.Node {
		if n == nil {
			return nil
		}
		if slots, ok := p.blockSlots[n]; ok {
			var kids []*richeditor.Node
			var prevSrcLast, prevDstLast rune
			prevHadSpace := true
			for _, slot := range slots {
				if slot.breakBoundary {
					kids = append(kids, slot.literal...)
					prevSrcLast, prevDstLast = 0, 0
					prevHadSpace = true
					continue
				}
				var slotNodes []*richeditor.Node
				if slot.literal != nil {
					slotNodes = slot.literal
				} else {
					full := slot.leadWS + translated[slot.segIdx] + slot.trailWS
					slotNodes = p.expandNodes(full, slot.marks)
				}
				outText := nodesEdgeText(slotNodes)
				if outText != "" {
					firstOut, lastOut := edgeRunes(outText)
					startsSpace := unicode.IsSpace(firstOut)
					endsSpace := unicode.IsSpace(lastOut)
					if !prevHadSpace && !startsSpace && needsBoundarySpace(prevSrcLast, slot.srcFirst, prevDstLast, firstOut) {
						kids = append(kids, p.schema.Text(" "))
					}
					if !endsSpace {
						prevSrcLast = slot.srcLast
						prevDstLast = lastOut
						prevHadSpace = false
					} else {
						prevSrcLast, prevDstLast = 0, 0
						prevHadSpace = true
					}
				}
				kids = append(kids, slotNodes...)
			}
			if rebuilt := n.Type.Create(n.Attrs, richeditor.FragmentFrom(kids...), n.Marks); rebuilt != nil {
				return rebuilt
			}
			return n
		}
		if n.ChildCount() == 0 {
			return n
		}
		kids := make([]*richeditor.Node, 0, n.ChildCount())
		changed := false
		for _, child := range n.Content.Content {
			rc := rebuild(child)
			if rc != child {
				changed = true
			}
			kids = append(kids, rc)
		}
		if !changed {
			return n
		}
		if rebuilt := n.Type.Create(n.Attrs, richeditor.FragmentFrom(kids...), n.Marks); rebuilt != nil {
			return rebuilt
		}
		return n
	}
	return RichDraft(rebuild(p.doc))
}

func (p *richTranslationPlan) expandNodes(text string, marks []*richeditor.Mark) []*richeditor.Node {
	if text == "" {
		return nil
	}
	matches := translationPlaceholderRe.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return []*richeditor.Node{p.schema.Text(text, marks...)}
	}
	var out []*richeditor.Node
	pos := 0
	for _, loc := range matches {
		if loc[0] > pos {
			out = append(out, p.schema.Text(text[pos:loc[0]], marks...))
		}
		match := text[loc[0]:loc[1]]
		if ph, ok := p.placeholders[strings.ToLower(match)]; ok {
			if ph.node != nil {
				out = append(out, ph.node)
			} else if ph.rawText != "" {
				out = append(out, p.schema.Text(ph.rawText, marks...))
			}
		} else {
			out = append(out, p.schema.Text(match, marks...))
		}
		pos = loc[1]
	}
	if pos < len(text) {
		out = append(out, p.schema.Text(text[pos:], marks...))
	}
	return out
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
	out := translated[0]
	if len(p.replacements) > 0 && out != "" {
		out = translationPlaceholderRe.ReplaceAllStringFunc(out, func(match string) string {
			if orig, ok := p.replacements[strings.ToLower(match)]; ok {
				return orig
			}
			return match
		})
	}
	return MarkdownDraft(p.prefix + out)
}
