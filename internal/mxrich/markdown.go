// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"bytes"
	"errors"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxlink"
	"crychic/internal/mdmath"
)

// DecodeOptions configures optional resolution when decoding Markdown into a
// richeditor document.
type DecodeOptions struct {
	// ResolveUserDisplayName supplies a display name for bare @user:server
	// mentions decoded from Markdown.
	ResolveUserDisplayName func(uid id.UserID) string
	// ResolveEmote resolves bare :shortcode: tokens into custom emote atoms.
	ResolveEmote func(shortcode string) (EmoteInfo, bool)
	// PreserveSlashCommand keeps slash commands ("/cmd ...", excluding "//")
	// as literal plain text instead of parsing Markdown formatting inside them.
	PreserveSlashCommand bool
}

var matrixMarkdownParser = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		extension.Strikethrough,
		extension.TaskList,
		mdmath.Extension,
		mdSpoilerExtension{},
		mdMatrixTokenExtension{},
	),
)

var (
	mdHTMLBreakRe = regexp.MustCompile(`(?i)^<br\s*/?>$`)
	mdSpoilerRe   = regexp.MustCompile(`^\|\|(?:((?:[^|\\]|\\.)+?)\|[^|])?`)
)

// DecodeMarkdown parses Matrix-flavored Markdown (CommonMark + GFM + TeX
// formulas + ||spoiler||) into a richeditor document.
func DecodeMarkdown(s *richeditor.Schema, source string) (*richeditor.Node, error) {
	return DecodeMarkdownWithOptions(s, source, DecodeOptions{})
}

// DecodeMarkdownWithOptions parses Matrix-flavored Markdown into a richeditor
// document using opts to resolve mentions and custom emotes.
func DecodeMarkdownWithOptions(s *richeditor.Schema, source string, opts DecodeOptions) (*richeditor.Node, error) {
	if s == nil {
		return nil, errors.New("mxrich: nil schema")
	}
	normalized := normalizeLineEndings(source)
	if opts.PreserveSlashCommand {
		if trimmed := strings.TrimLeft(normalized, " \t"); strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
			return decodePlainText(s, normalized), nil
		}
	}
	src := []byte(normalized)
	root := matrixMarkdownParser.Parser().Parse(text.NewReader(src))
	d := &mdDecoder{s: s, src: src, opts: opts}
	blocks := d.blocks(root)
	if len(blocks) == 0 {
		return s.TopNode.CreateAndFill(nil, nil, nil), nil
	}
	doc := s.TopNode.CreateAndFill(nil, richeditor.FragmentFrom(blocks...), nil)
	if doc == nil {
		return decodePlainText(s, source), nil
	}
	return doc, nil
}

// EncodeMarkdown serializes doc to Matrix-flavored Markdown suitable for
// clipboard plain text and source-mode editing.
func EncodeMarkdown(doc *richeditor.Node) string {
	if doc == nil || doc.ChildCount() == 0 {
		return ""
	}
	if IsSlashCommandDoc(doc) {
		return EncodePlainText(doc)
	}
	if first := doc.FirstChild(); doc.IsTextblock() || (first != nil && first.IsInline()) {
		return encodeMDInlineRun(doc.Content.Content, mdCtxParagraph)
	}
	blocks := trimEmptyEdgeBlocks(doc)
	if len(blocks) == 0 {
		return ""
	}
	return encodeMDBlocks(blocks)
}

// StripSlashEscape removes one leading '/' from a document whose first
// paragraph starts with "//" (the command-escape prefix), preserving all
// formatting marks and subsequent nodes.
func StripSlashEscape(doc *richeditor.Node) *richeditor.Node {
	if doc == nil || doc.ChildCount() == 0 || doc.Type == nil || doc.Type.Schema == nil {
		return doc
	}
	first := doc.FirstChild()
	if first == nil || first.Type.Name != "paragraph" || first.ChildCount() == 0 {
		return doc
	}
	lead := first.FirstChild()
	if lead == nil || !lead.IsText() {
		return doc
	}
	trimmed := strings.TrimLeft(lead.Text, " \t")
	if !strings.HasPrefix(trimmed, "//") {
		return doc
	}
	wsLen := len(lead.Text) - len(trimmed)
	updatedLead := doc.Type.Schema.Text(lead.Text[:wsLen]+trimmed[1:], lead.Marks...)
	inlines := make([]*richeditor.Node, first.ChildCount())
	inlines[0] = updatedLead
	for i := 1; i < first.ChildCount(); i++ {
		inlines[i] = first.Child(i)
	}
	updatedFirst := first.Type.Create(first.Attrs, richeditor.FragmentFrom(inlines...), first.Marks)
	if updatedFirst == nil {
		return doc
	}
	blocks := make([]*richeditor.Node, doc.ChildCount())
	blocks[0] = updatedFirst
	for i := 1; i < doc.ChildCount(); i++ {
		blocks[i] = doc.Child(i)
	}
	if updated := doc.Type.Create(doc.Attrs, richeditor.FragmentFrom(blocks...), doc.Marks); updated != nil {
		return updated
	}
	return doc
}

// --- Goldmark spoiler inline parser ---

var mdSpoilerKind = ast.NewNodeKind("MatrixSpoiler")

type mdSpoilerNode struct {
	ast.BaseInline
	reason string
}

func (n *mdSpoilerNode) Kind() ast.NodeKind            { return mdSpoilerKind }
func (n *mdSpoilerNode) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

type mdSpoilerDelimProc struct{}

func (mdSpoilerDelimProc) IsDelimiter(b byte) bool { return b == '|' }
func (mdSpoilerDelimProc) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}
func (mdSpoilerDelimProc) OnMatch(int) ast.Node { return &mdSpoilerNode{} }

var (
	mdSpoilerProc       = mdSpoilerDelimProc{}
	mdSpoilerContextKey = parser.NewContextKey()
)

type mdSpoilerState struct {
	reason string
	bottom *parser.Delimiter
}

type mdSpoilerParser struct{}

func (mdSpoilerParser) Trigger() []byte { return []byte{'|'} }

func (mdSpoilerParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, segment := block.PeekLine()
	if cur, ok := pc.Get(mdSpoilerContextKey).(mdSpoilerState); ok && cur.bottom.Parent() == parent {
		if !bytes.HasPrefix(line, []byte("||")) {
			return nil
		}
		block.Advance(2)
		pc.Set(mdSpoilerContextKey, nil)
		n := &mdSpoilerNode{reason: cur.reason}
		parser.ProcessDelimiters(cur.bottom, pc)
		for c := cur.bottom.NextSibling(); c != nil; {
			next := c.NextSibling()
			parent.RemoveChild(parent, c)
			n.AppendChild(n, c)
			c = next
		}
		cur.bottom.Length = 0
		pc.RemoveDelimiter(cur.bottom)
		return n
	}
	match := mdSpoilerRe.FindSubmatch(line)
	if match == nil {
		return nil
	}
	length := 2
	reason := string(match[1])
	if len(reason) > 0 {
		length += len(match[1]) + 1
		reason = string(util.UnescapePunctuations(match[1]))
	}
	block.Advance(length)
	delim := parser.NewDelimiter(true, false, length, '|', mdSpoilerProc)
	delim.Segment = segment.WithStop(segment.Start + length)
	pc.PushDelimiter(delim)
	pc.Set(mdSpoilerContextKey, mdSpoilerState{reason: reason, bottom: delim})
	return delim
}

func (mdSpoilerParser) CloseBlock(parent ast.Node, pc parser.Context) {
	if cur, ok := pc.Get(mdSpoilerContextKey).(mdSpoilerState); ok && cur.bottom.Parent() == parent {
		pc.Set(mdSpoilerContextKey, nil)
	}
}

type mdSpoilerExtension struct{}

func (mdSpoilerExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(util.Prioritized(mdSpoilerParser{}, 500)))
}

var kindMDMatrixToken = ast.NewNodeKind("MatrixToken")

type mdMatrixTokenNode struct {
	ast.BaseInline
	segment text.Segment
}

func (*mdMatrixTokenNode) Kind() ast.NodeKind { return kindMDMatrixToken }
func (n *mdMatrixTokenNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Token": string(n.segment.Value(src))}, nil)
}

// mdMatrixTokenParser shields bare @user:server, @room, #alias:server, and
// :shortcode: tokens from Goldmark emphasis parsing so underscores inside user
// IDs, room aliases, and emoji shortcodes are never turned into <em> tags.
type mdMatrixTokenParser struct{}

func (mdMatrixTokenParser) Trigger() []byte { return []byte{'@', '#', ':'} }

func (mdMatrixTokenParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, segment := block.PeekLine()
	if len(line) == 0 {
		return nil
	}
	src := block.Source()
	hasPrev := segment.Start > 0
	var prev byte
	if hasPrev {
		prev = src[segment.Start-1]
	}
	s := string(line)
	emit := func(n int) ast.Node {
		block.Advance(n)
		return &mdMatrixTokenNode{segment: text.NewSegment(segment.Start, segment.Start+n)}
	}
	switch line[0] {
	case '@':
		if hasPrev && !isMentionBoundaryBefore(prev) {
			return nil
		}
		if isRoomMentionAt(s) {
			return emit(len("@room"))
		}
		if seg, ok := mxlink.BareRefAt(s); ok && seg.User != "" {
			return emit(len(seg.Text))
		}
	case '#':
		if hasPrev && !mxlink.IsBoundaryBefore(prev) {
			return nil
		}
		if seg, ok := mxlink.BareRefAt(s); ok && seg.Room != "" {
			return emit(len(seg.Text))
		}
	case ':':
		if strings.HasPrefix(s, "://") {
			return nil
		}
		if end := matrixTokenShortcodeEnd(s); end > 0 {
			return emit(end + 1)
		}
	}
	return nil
}

// matrixTokenShortcodeEnd finds the closing ':' of a :shortcode: token at s[0],
// rejecting Markdown inline delimiters so expressions like "foo:**bold**:bar"
// still parse normally.
func matrixTokenShortcodeEnd(s string) int {
	for j := 1; j < len(s); j++ {
		c := s[j]
		if c == ':' {
			if j > 1 {
				return j
			}
			return -1
		}
		switch c {
		case ' ', '\t', '\n', '\r', '\x60', '<', '>', '*', '[', ']', '|', '\\', '(', ')', '$':
			return -1
		case '~':
			if j+1 < len(s) && s[j+1] == '~' {
				return -1
			}
		}
	}
	return -1
}

type mdMatrixTokenExtension struct{}

func (mdMatrixTokenExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(util.Prioritized(mdMatrixTokenParser{}, 200)))
}

// --- Markdown -> richeditor.Node decoder ---

type mdDecoder struct {
	s    *richeditor.Schema
	src  []byte
	opts DecodeOptions
}

func (m *mdDecoder) makeBlock(name string, attrs richeditor.Attrs, kids ...*richeditor.Node) *richeditor.Node {
	t := m.s.Nodes[name]
	if t == nil {
		return nil
	}
	frag := richeditor.FragmentFrom(compactNonNil(kids)...)
	if t.ValidContent(frag) {
		return t.Create(attrs, frag, nil)
	}
	return t.CreateAndFill(attrs, frag, nil)
}

func (m *mdDecoder) blocks(parent ast.Node) []*richeditor.Node {
	return m.siblings(parent.FirstChild(), nil)
}

func (m *mdDecoder) siblings(first, end ast.Node) []*richeditor.Node {
	var out []*richeditor.Node
	for c := first; c != end; c = c.NextSibling() {
		if tex, display, ok := mdmath.AsFormula(c, m.src); ok {
			if display {
				if t := m.s.Nodes[NodeMathBlock]; t != nil {
					out = append(out, t.Create(richeditor.Attrs{"tex": tex}, nil, nil))
					continue
				}
			}
			if t := m.s.Nodes[NodeMathInline]; t != nil {
				out = append(out, m.makeBlock("paragraph", nil, t.Create(richeditor.Attrs{"tex": tex}, nil, nil)))
			}
			continue
		}
		switch n := c.(type) {
		case *ast.Paragraph, *ast.TextBlock:
			out = append(out, m.splitBlocks("paragraph", nil, m.inline(c, nil))...)
		case *ast.Heading:
			out = append(out, m.splitBlocks("heading", richeditor.Attrs{"level": n.Level}, m.inline(c, nil))...)
		case *ast.Blockquote:
			kids := m.blocks(c)
			if len(kids) == 0 {
				kids = []*richeditor.Node{m.makeBlock("paragraph", nil)}
			}
			out = append(out, m.makeBlock("blockquote", nil, kids...))
		case *ast.FencedCodeBlock:
			var attrs richeditor.Attrs
			if lang := sanitizeCodeLanguage(unescapeMarkdown(n.Language(m.src))); lang != "" {
				attrs = richeditor.Attrs{"language": lang}
			}
			out = append(out, m.codeBlock(c, attrs))
		case *ast.CodeBlock:
			out = append(out, m.codeBlock(c, nil))
		case *ast.ThematicBreak:
			if t := m.s.Nodes["horizontalRule"]; t != nil {
				out = append(out, t.Create(nil, nil, nil))
			}
		case *ast.List:
			out = append(out, m.list(n)...)
		case *east.Table:
			if tbl := m.table(n); tbl != nil {
				out = append(out, tbl)
			}
		case *ast.HTMLBlock:
			if fold, last := m.detailsBlock(n, end); fold != nil {
				out = append(out, fold)
				c = last
				continue
			}
			raw := m.htmlBlockSource(n)
			trimmed := strings.TrimSpace(raw)
			lower := strings.ToLower(trimmed)
			switch {
			case mdHTMLBreakRe.MatchString(trimmed):
				if t := m.s.Nodes["hardBreak"]; t != nil {
					out = append(out, m.makeBlock("paragraph", nil, t.Create(nil, nil, nil)))
				}
			case strings.HasPrefix(lower, "<table") && strings.Contains(lower, "</table>"):
				if doc, err := DecodeMatrix(m.s, "", raw); err == nil && doc != nil &&
					doc.ChildCount() > 0 && doc.FirstChild().Type.Name == "table" {
					out = append(out, doc.Content.Content...)
				} else if literal := strings.TrimSuffix(raw, "\n"); literal != "" {
					out = append(out, decodePlainText(m.s, literal).Content.Content...)
				}
			default:
				if literal := strings.TrimSuffix(raw, "\n"); literal != "" {
					out = append(out, decodePlainText(m.s, literal).Content.Content...)
				}
			}
		}
	}
	return compactNonNil(out)
}

func (m *mdDecoder) htmlBlockSource(n *ast.HTMLBlock) string {
	var b bytes.Buffer
	for i := range n.Lines().Len() {
		l := n.Lines().At(i)
		b.Write(l.Value(m.src))
	}
	if n.HasClosure() {
		b.Write(n.ClosureLine.Value(m.src))
	}
	return b.String()
}

// detailsBlock parses a GitHub-style <details> block spanning one or more
// Markdown sibling blocks until a matching </details>.
func (m *mdDecoder) detailsBlock(openBlock *ast.HTMLBlock, end ast.Node) (*richeditor.Node, ast.Node) {
	if m.s.Nodes["details"] == nil {
		return nil, openBlock
	}
	src := m.htmlBlockSource(openBlock)
	lower := strings.ToLower(strings.TrimSpace(src))
	if !strings.HasPrefix(lower, "<details") {
		return nil, openBlock
	}
	// Single HTML block containing the full <details>...</details>.
	if strings.Contains(lower, "</details>") {
		if doc, err := DecodeMatrix(m.s, "", src); err == nil && doc != nil && doc.ChildCount() > 0 && doc.FirstChild().Type.Name == "details" {
			return doc.FirstChild(), openBlock
		}
		return nil, openBlock
	}
	// Find matching closing </details> sibling.
	depth := 1
	var closer ast.Node
	for cur := openBlock.NextSibling(); cur != end; cur = cur.NextSibling() {
		hb, ok := cur.(*ast.HTMLBlock)
		if !ok {
			continue
		}
		s := strings.ToLower(m.htmlBlockSource(hb))
		depth += strings.Count(s, "<details")
		depth -= strings.Count(s, "</details>")
		if depth <= 0 {
			closer = cur
			break
		}
	}
	if closer == nil {
		return nil, openBlock
	}
	// Extract summary from the opening HTML block.
	var summaryInlines []*richeditor.Node
	var extraBody []*richeditor.Node
	if nodes, err := nethtml.ParseFragment(strings.NewReader(src+"</details>"), &nethtml.Node{
		Type: nethtml.ElementNode, Data: "body", DataAtom: atom.Body,
	}); err == nil {
		hd := &matrixHTMLDecoder{s: m.s}
		for _, n := range nodes {
			if n.Type == nethtml.ElementNode && strings.EqualFold(n.Data, "details") {
				var rest []*nethtml.Node
				found := false
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if !found && c.Type == nethtml.ElementNode && strings.EqualFold(c.Data, "summary") {
						summaryInlines = hd.inlineChildren(c, nil)
						found = true
						continue
					}
					rest = append(rest, c)
				}
				extraBody = hd.blocksFromNodes(rest, nil)
				break
			}
		}
	}
	bodyBlocks := append(extraBody, m.siblings(openBlock.NextSibling(), closer)...)
	if len(bodyBlocks) == 0 {
		bodyBlocks = []*richeditor.Node{m.makeBlock("paragraph", nil)}
	}
	summary := m.makeBlock("detailsSummary", nil, summaryInlines...)
	content := m.makeBlock("detailsContent", nil, bodyBlocks...)
	return m.makeBlock("details", richeditor.Attrs{"open": true}, summary, content), closer
}

func (m *mdDecoder) splitBlocks(name string, attrs richeditor.Attrs, inlines []*richeditor.Node) []*richeditor.Node {
	var out, run []*richeditor.Node
	flush := func() {
		if len(run) > 0 {
			if b := m.makeBlock(name, attrs, run...); b != nil {
				out = append(out, b)
			}
			run = nil
		}
	}
	for _, n := range inlines {
		if n == nil {
			continue
		}
		if n.IsBlock() {
			flush()
			out = append(out, n)
		} else {
			run = append(run, n)
		}
	}
	flush()
	if len(out) == 0 {
		if b := m.makeBlock(name, attrs); b != nil {
			out = []*richeditor.Node{b}
		}
	}
	return out
}

func (m *mdDecoder) codeBlock(n ast.Node, attrs richeditor.Attrs) *richeditor.Node {
	var b bytes.Buffer
	for i := range n.Lines().Len() {
		l := n.Lines().At(i)
		b.Write(l.Value(m.src))
	}
	body := strings.TrimSuffix(b.String(), "\n")
	var kids []*richeditor.Node
	if body != "" {
		kids = []*richeditor.Node{m.s.Text(body)}
	}
	return m.makeBlock("codeBlock", attrs, kids...)
}

func mdIsTaskItem(item ast.Node) (checked, ok bool) {
	first := item.FirstChild()
	if first == nil {
		return false, false
	}
	if box, is := first.FirstChild().(*east.TaskCheckBox); is {
		return box.IsChecked, true
	}
	return false, false
}

func (m *mdDecoder) list(l *ast.List) []*richeditor.Node {
	hasTaskSchema := m.s.Nodes["taskList"] != nil && m.s.Nodes["taskItem"] != nil
	var out, run []*richeditor.Node
	runIsTask := false
	flush := func() {
		if len(run) == 0 {
			return
		}
		switch {
		case runIsTask && hasTaskSchema:
			out = append(out, m.makeBlock("taskList", nil, run...))
		case l.IsOrdered():
			var attrs richeditor.Attrs
			if l.Start != 1 {
				attrs = richeditor.Attrs{"start": l.Start}
			}
			out = append(out, m.makeBlock("orderedList", attrs, run...))
		default:
			out = append(out, m.makeBlock("bulletList", nil, run...))
		}
		run = nil
	}
	for c := l.FirstChild(); c != nil; c = c.NextSibling() {
		checked, isTask := mdIsTaskItem(c)
		isTask = isTask && hasTaskSchema
		if isTask != runIsTask {
			flush()
			runIsTask = isTask
		}
		kids := m.blocks(c)
		if len(kids) == 0 || kids[0].Type.Name != "paragraph" {
			kids = append([]*richeditor.Node{m.makeBlock("paragraph", nil)}, kids...)
		}
		if isTask {
			run = append(run, m.makeBlock("taskItem", richeditor.Attrs{"checked": checked}, kids...))
		} else {
			run = append(run, m.makeBlock("listItem", nil, kids...))
		}
	}
	flush()
	return compactNonNil(out)
}

func (m *mdDecoder) table(t *east.Table) *richeditor.Node {
	if m.s.Nodes["table"] == nil {
		return nil
	}
	width := 0
	for r := t.FirstChild(); r != nil; r = r.NextSibling() {
		width = max(width, r.ChildCount())
	}
	var rows []*richeditor.Node
	for r := t.FirstChild(); r != nil; r = r.NextSibling() {
		_, isHeader := r.(*east.TableHeader)
		cellName := "tableCell"
		if isHeader {
			cellName = "tableHeader"
		}
		var cells []*richeditor.Node
		for c := r.FirstChild(); c != nil; c = c.NextSibling() {
			cellBlocks := m.splitBlocks("paragraph", nil, m.inline(c, nil))
			cells = append(cells, m.makeBlock(cellName, nil, cellBlocks...))
		}
		for len(cells) < width {
			cells = append(cells, m.makeBlock(cellName, nil, m.makeBlock("paragraph", nil)))
		}
		rows = append(rows, m.makeBlock("tableRow", nil, cells...))
	}
	if len(rows) == 0 {
		return nil
	}
	return m.makeBlock("table", nil, rows...)
}

func (m *mdDecoder) withMark(marks []*richeditor.Mark, name string, attrs richeditor.Attrs) []*richeditor.Mark {
	t := m.s.Marks[name]
	if t == nil {
		return marks
	}
	return t.Create(attrs).AddToSet(marks)
}

func (m *mdDecoder) withoutMark(marks []*richeditor.Mark, name string) []*richeditor.Mark {
	var out []*richeditor.Mark
	for _, mk := range marks {
		if mk.Type.Name != name {
			out = append(out, mk)
		}
	}
	return out
}

func (m *mdDecoder) rawHTMLText(n *ast.RawHTML) string {
	var b bytes.Buffer
	for i := range n.Segments.Len() {
		s := n.Segments.At(i)
		b.Write(s.Value(m.src))
	}
	return b.String()
}

// hasMatchingCloseRawHTML reports whether an open inline HTML tag at the
// preceding sibling has a balanced closing tag among the remaining siblings.
func (m *mdDecoder) hasMatchingCloseRawHTML(next ast.Node, openTag, closeTag string) bool {
	depth := 1
	for s := next; s != nil; s = s.NextSibling() {
		raw, ok := s.(*ast.RawHTML)
		if !ok {
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(m.rawHTMLText(raw)))
		switch lower {
		case openTag:
			depth++
		case closeTag:
			depth--
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func (m *mdDecoder) inline(parent ast.Node, marks []*richeditor.Mark) []*richeditor.Node {
	var out []*richeditor.Node
	curMarks := marks
	var openTagCount map[string]int
	var textBuf strings.Builder
	flushText := func() {
		if textBuf.Len() == 0 {
			return
		}
		out = append(out, m.decodeInlineText(textBuf.String(), curMarks)...)
		textBuf.Reset()
	}
	openInlineTag := func(raw, openTag, closeTag, markName string, next ast.Node) {
		if m.s.Marks[markName] != nil && m.hasMatchingCloseRawHTML(next, openTag, closeTag) {
			if openTagCount == nil {
				openTagCount = make(map[string]int, 3)
			}
			openTagCount[markName]++
			curMarks = m.withMark(curMarks, markName, nil)
			return
		}
		textBuf.WriteString(raw)
	}
	closeInlineTag := func(raw, markName string) {
		if openTagCount[markName] > 0 {
			openTagCount[markName]--
			if openTagCount[markName] == 0 {
				curMarks = m.withoutMark(curMarks, markName)
			}
			return
		}
		textBuf.WriteString(raw)
	}
	for c := parent.FirstChild(); c != nil; c = c.NextSibling() {
		if tex, display, ok := mdmath.AsFormula(c, m.src); ok {
			flushText()
			if display {
				if t := m.s.Nodes[NodeMathBlock]; t != nil {
					out = append(out, t.Create(richeditor.Attrs{"tex": tex}, nil, nil))
					continue
				}
			}
			if t := m.s.Nodes[NodeMathInline]; t != nil {
				out = append(out, t.Create(richeditor.Attrs{"tex": tex}, nil, curMarks))
			}
			continue
		}
		switch n := c.(type) {
		case *ast.Text:
			if txt := unescapeMarkdown(n.Value(m.src)); txt != "" {
				textBuf.WriteString(txt)
			}
			if n.HardLineBreak() || n.SoftLineBreak() {
				flushText()
				if t := m.s.Nodes["hardBreak"]; t != nil {
					out = append(out, t.Create(nil, nil, curMarks))
				}
			}
			continue
		case *mdMatrixTokenNode:
			if txt := string(n.segment.Value(m.src)); txt != "" {
				textBuf.WriteString(txt)
			}
			continue
		case *ast.String:
			if txt := string(n.Value); txt != "" {
				textBuf.WriteString(txt)
			}
			continue
		}
		flushText()
		switch n := c.(type) {
		case *mdSpoilerNode:
			out = append(out, m.inline(c, m.withMark(curMarks, MarkSpoiler, richeditor.Attrs{"reason": strings.TrimSpace(n.reason)}))...)
		case *ast.RawHTML:
			raw := m.rawHTMLText(n)
			lower := strings.ToLower(strings.TrimSpace(raw))
			switch {
			case mdHTMLBreakRe.MatchString(lower):
				if t := m.s.Nodes["hardBreak"]; t != nil {
					out = append(out, t.Create(nil, nil, curMarks))
				}
			case lower == "<u>":
				openInlineTag(raw, "<u>", "</u>", "underline", c.NextSibling())
			case lower == "</u>":
				closeInlineTag(raw, "underline")
			case lower == "<sub>":
				openInlineTag(raw, "<sub>", "</sub>", "subscript", c.NextSibling())
			case lower == "</sub>":
				closeInlineTag(raw, "subscript")
			case lower == "<sup>":
				openInlineTag(raw, "<sup>", "</sup>", "superscript", c.NextSibling())
			case lower == "</sup>":
				closeInlineTag(raw, "superscript")
			default:
				textBuf.WriteString(raw)
			}
		case *ast.Emphasis:
			name := "italic"
			if n.Level == 2 {
				name = "bold"
			}
			out = append(out, m.inline(c, m.withMark(curMarks, name, nil))...)
		case *east.Strikethrough:
			out = append(out, m.inline(c, m.withMark(curMarks, "strike", nil))...)
		case *ast.CodeSpan:
			var b bytes.Buffer
			for k := c.FirstChild(); k != nil; k = k.NextSibling() {
				if t, ok := k.(*ast.Text); ok {
					b.Write(t.Value(m.src))
				}
			}
			if b.Len() > 0 {
				code := strings.ReplaceAll(b.String(), "\n", " ")
				out = append(out, m.s.Text(code, m.withMark(curMarks, "code", nil)...))
			}
		case *ast.Link:
			dest := strings.TrimSpace(unescapeMarkdown(n.Destination))
			if link, ok := mxlink.Parse(dest); ok {
				label := strings.TrimSpace(m.plainInlineText(c))
				if link.User != "" {
					if t := m.s.Nodes[NodeMention]; t != nil {
						if label == string(link.User) {
							label = ""
						}
						out = append(out, t.Create(richeditor.Attrs{"id": string(link.User), "label": label}, nil, curMarks))
						continue
					}
				}
				if link.Room != "" {
					if t := m.s.Nodes[NodeRoomMention]; t != nil {
						if label == link.Room {
							label = ""
						}
						out = append(out, t.Create(richeditor.Attrs{
							"target":  link.Room,
							"label":   label,
							"eventId": string(link.Event),
							"via":     strings.Join(link.Via, ","),
						}, nil, curMarks))
						continue
					}
				}
			}
			if IsSafeLinkURL(dest) {
				attrs := richeditor.Attrs{"href": dest}
				if title := unescapeMarkdown(n.Title); title != "" {
					attrs["title"] = title
				}
				out = append(out, m.inline(c, m.withMark(curMarks, "link", attrs))...)
			} else {
				out = append(out, m.inline(c, curMarks)...)
			}
		case *ast.AutoLink:
			href := string(n.URL(m.src))
			if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(href), "mailto:") {
				href = "mailto:" + href
			}
			label := string(n.Label(m.src))
			if IsSafeLinkURL(href) {
				out = append(out, m.s.Text(label, m.withMark(curMarks, "link", richeditor.Attrs{"href": href})...))
			} else {
				out = append(out, m.s.Text(label, curMarks...))
			}
		case *ast.Image:
			if alt := strings.TrimSpace(m.plainInlineText(c)); alt != "" {
				out = append(out, m.s.Text(alt, curMarks...))
			}
		case *east.TaskCheckBox:
		}
	}
	flushText()
	return out
}

func (m *mdDecoder) plainInlineText(parent ast.Node) string {
	var b strings.Builder
	for c := parent.FirstChild(); c != nil; c = c.NextSibling() {
		switch n := c.(type) {
		case *ast.Text:
			b.WriteString(unescapeMarkdown(n.Value(m.src)))
		case *mdMatrixTokenNode:
			b.Write(n.segment.Value(m.src))
		case *ast.String:
			b.Write(n.Value)
		default:
			b.WriteString(m.plainInlineText(c))
		}
	}
	return b.String()
}

// decodeInlineText splits bare @room, @user:server, #alias:server, and
// resolved :shortcode: tokens into Matrix atoms when outside code and links.
func (m *mdDecoder) decodeInlineText(text string, marks []*richeditor.Mark) []*richeditor.Node {
	if findMark(marks, "code") != nil || findMark(marks, "link") != nil {
		return []*richeditor.Node{m.s.Text(text, marks...)}
	}
	mentionType := m.s.Nodes[NodeMention]
	roomType := m.s.Nodes[NodeRoomMention]
	emoteType := m.s.Nodes[NodeCustomEmote]

	var out []*richeditor.Node
	pos := 0
	n := len(text)
	flush := func(end int) {
		if end > pos {
			out = append(out, m.s.Text(text[pos:end], marks...))
		}
	}

	for i := 0; i < n; {
		ch := text[i]
		if ch == '@' && mentionType != nil && (i == 0 || isMentionBoundaryBefore(text[i-1])) {
			if isRoomMentionAt(text[i:]) {
				flush(i)
				out = append(out, mentionType.Create(richeditor.Attrs{"id": "@room", "label": ""}, nil, marks))
				i += len("@room")
				pos = i
				continue
			}
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.User != "" {
				flush(i)
				var label string
				if m.opts.ResolveUserDisplayName != nil {
					label = strings.TrimSpace(m.opts.ResolveUserDisplayName(seg.User))
				}
				out = append(out, mentionType.Create(richeditor.Attrs{"id": string(seg.User), "label": label}, nil, marks))
				i += len(seg.Text)
				pos = i
				continue
			}
		}
		if ch == '#' && roomType != nil && (i == 0 || mxlink.IsBoundaryBefore(text[i-1])) {
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.Room != "" {
				flush(i)
				out = append(out, roomType.Create(richeditor.Attrs{
					"target":  seg.Room,
					"label":   "",
					"eventId": "",
					"via":     "",
				}, nil, marks))
				i += len(seg.Text)
				pos = i
				continue
			}
		}
		if ch == ':' && emoteType != nil && m.opts.ResolveEmote != nil {
			if end := shortcodeEnd(text, i); end > 0 {
				sc := text[i+1 : end]
				if em, ok := m.opts.ResolveEmote(sc); ok && IsValidMXC(string(em.Src)) {
					flush(i)
					code := strings.Trim(strings.TrimSpace(em.Shortcode), ":")
					if code == "" {
						code = sc
					}
					alt := strings.TrimSpace(em.Alt)
					if alt == "" {
						alt = code
					}
					out = append(out, emoteType.Create(richeditor.Attrs{
						"src":       string(em.Src),
						"shortcode": code,
						"alt":       alt,
					}, nil, marks))
					i = end + 1
					pos = i
					continue
				}
			}
		}
		i++
	}
	flush(n)
	return out
}

func unescapeMarkdown(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	unescaped := string(util.UnescapePunctuations(raw))
	if strings.Contains(unescaped, "&") {
		unescaped = html.UnescapeString(unescaped)
	}
	return unescaped
}

// --- richeditor.Node -> Markdown encoder ---

type mdInlineCtx uint8

const (
	mdCtxParagraph mdInlineCtx = iota
	mdCtxHeading
	mdCtxCell
)

func encodeMDBlocks(blocks []*richeditor.Node) string {
	var parts []string
	for _, blk := range blocks {
		if s := encodeMDBlock(blk); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

func encodeMDBlock(n *richeditor.Node) string {
	switch n.Type.Name {
	case "paragraph":
		return encodeMDInlineRun(n.Content.Content, mdCtxParagraph)
	case "heading":
		level := min(max(int(n.AttrNum("level")), 1), 6)
		return strings.Repeat("#", level) + " " + encodeMDInlineRun(n.Content.Content, mdCtxHeading)
	case "blockquote":
		inner := encodeMDBlocks(n.Content.Content)
		if inner == "" {
			return ""
		}
		lines := strings.Split(inner, "\n")
		for i, line := range lines {
			if line == "" {
				lines[i] = ">"
			} else {
				lines[i] = "> " + line
			}
		}
		return strings.Join(lines, "\n")
	case "codeBlock":
		body := n.TextContent()
		fence := backtickFence(body, 3)
		lang := sanitizeCodeLanguage(n.AttrStr("language"))
		return fence + lang + "\n" + body + "\n" + fence
	case "horizontalRule":
		return "---"
	case NodeMathBlock:
		return "$$\n" + n.AttrStr("tex") + "\n$$"
	case "bulletList", "orderedList", "taskList":
		return encodeMDList(n)
	case "table":
		return encodeMDTable(n)
	case "details":
		var summary, body string
		if n.ChildCount() > 0 {
			summary = encodeMDInlineRun(n.Child(0).Content.Content, mdCtxHeading)
		}
		if n.ChildCount() > 1 {
			body = encodeMDBlocks(n.Child(1).Content.Content)
		}
		if body != "" {
			body += "\n\n"
		}
		return "<details>\n<summary>" + summary + "</summary>\n\n" + body + "</details>"
	default:
		if n.IsTextblock() {
			return encodeMDInlineRun(n.Content.Content, mdCtxParagraph)
		}
		return encodeMDBlocks(n.Content.Content)
	}
}

func encodeMDList(n *richeditor.Node) string {
	start := 1
	if n.Type.Name == "orderedList" {
		if _, ok := n.Attrs["start"]; ok {
			start = max(int(n.AttrNum("start")), 0)
		}
	}
	var items []string
	for i, item := range n.Content.Content {
		var prefix string
		switch n.Type.Name {
		case "orderedList":
			prefix = strconv.Itoa(start+i) + ". "
		case "taskList":
			if checked, _ := item.Attrs["checked"].(bool); checked {
				prefix = "- [x] "
			} else {
				prefix = "- [ ] "
			}
		default:
			prefix = "- "
		}
		body := encodeMDBlocks(item.Content.Content)
		indent := strings.Repeat(" ", len(prefix))
		lines := strings.Split(body, "\n")
		for j, line := range lines {
			if j == 0 {
				lines[j] = prefix + line
			} else if line != "" {
				lines[j] = indent + line
			}
		}
		items = append(items, strings.Join(lines, "\n"))
	}
	return strings.Join(items, "\n")
}

func encodeMDTable(n *richeditor.Node) string {
	if !isPipeTable(n) {
		enc := &matrixEncoder{seenUser: map[id.UserID]struct{}{}}
		var b strings.Builder
		enc.htmlTable(&b, n)
		return strings.ReplaceAll(b.String(), "\n", "&#10;")
	}
	var lines []string
	for r, row := range n.Content.Content {
		cells := make([]string, row.ChildCount())
		for i, cell := range row.Content.Content {
			cells[i] = encodeMDInlineRun(cell.FirstChild().Content.Content, mdCtxCell)
		}
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
		if r == 0 {
			lines = append(lines, "|"+strings.Repeat(" --- |", len(cells)))
		}
	}
	return strings.Join(lines, "\n")
}

func isPipeTable(n *richeditor.Node) bool {
	if n.ChildCount() == 0 || n.FirstChild().ChildCount() == 0 {
		return false
	}
	cols := n.FirstChild().ChildCount()
	for r, row := range n.Content.Content {
		if row.ChildCount() != cols {
			return false
		}
		for _, cell := range row.Content.Content {
			if int(cell.AttrNum("colspan")) > 1 || int(cell.AttrNum("rowspan")) > 1 {
				return false
			}
			if cell.ChildCount() != 1 || cell.FirstChild().Type.Name != "paragraph" {
				return false
			}
			if (r == 0) != (cell.Type.Name == "tableHeader") {
				return false
			}
		}
	}
	return true
}

func encodeMDInlineRun(nodes []*richeditor.Node, ctx mdInlineCtx) string {
	var b strings.Builder
	var open []*richeditor.Mark
	closeTo := func(keep int) {
		for i := len(open) - 1; i >= keep; i-- {
			writeMDMarkClose(&b, open[i])
		}
		open = open[:keep]
	}

	for _, n := range nodes {
		want := orderedSafeMarks(n.Marks)
		// Code spans are emitted atomically per node so backticks stay balanced.
		var codeMark *richeditor.Mark
		var outer []*richeditor.Mark
		for _, mk := range want {
			if mk.Type.Name == "code" {
				codeMark = mk
			} else {
				outer = append(outer, mk)
			}
		}
		common := 0
		for common < len(open) && common < len(outer) && markEq(open[common], outer[common]) {
			common++
		}
		closeTo(common)
		for i := common; i < len(outer); i++ {
			writeMDMarkOpen(&b, outer[i])
			open = append(open, outer[i])
		}
		switch {
		case n.IsText() && codeMark != nil:
			b.WriteString(encodeMDCodeSpan(n.Text))
		case n.IsText():
			b.WriteString(escapeMDText(n.Text, ctx))
		case n.Type.Name == "hardBreak":
			if ctx == mdCtxParagraph {
				b.WriteByte('\n')
			} else {
				b.WriteString("<br/>")
			}
		case n.Type.Name == NodeMathInline:
			b.WriteString("$" + n.AttrStr("tex") + "$")
		case n.Type.Name == NodeMention:
			b.WriteString(n.AttrStr("id"))
		case n.Type.Name == NodeRoomMention:
			b.WriteString(roomMentionFallback(n))
		case n.Type.Name == NodeCustomEmote:
			b.WriteString(emoteShortcodeToken(n))
		case n.Type.Spec.LeafText != nil:
			b.WriteString(n.Type.Spec.LeafText(n))
		}
	}
	closeTo(0)
	return b.String()
}

func writeMDMarkOpen(b *strings.Builder, m *richeditor.Mark) {
	switch m.Type.Name {
	case MarkSpoiler:
		if reason := strings.TrimSpace(attrStr(m.Attrs, "reason")); reason != "" {
			b.WriteString("||" + strings.ReplaceAll(reason, "|", "\\|") + "|")
		} else {
			b.WriteString("||")
		}
	case "link":
		b.WriteByte('[')
	case "bold":
		b.WriteString("**")
	case "italic":
		b.WriteByte('*')
	case "strike":
		b.WriteString("~~")
	case "underline":
		b.WriteString("<u>")
	case "subscript":
		b.WriteString("<sub>")
	case "superscript":
		b.WriteString("<sup>")
	}
}

func writeMDMarkClose(b *strings.Builder, m *richeditor.Mark) {
	switch m.Type.Name {
	case MarkSpoiler:
		b.WriteString("||")
	case "link":
		href := strings.TrimSpace(attrStr(m.Attrs, "href"))
		if strings.ContainsAny(href, " ()\t\n") {
			b.WriteString("](<" + href + ">)")
		} else {
			b.WriteString("](" + href + ")")
		}
	case "bold":
		b.WriteString("**")
	case "italic":
		b.WriteByte('*')
	case "strike":
		b.WriteString("~~")
	case "underline":
		b.WriteString("</u>")
	case "subscript":
		b.WriteString("</sub>")
	case "superscript":
		b.WriteString("</sup>")
	}
}

func encodeMDCodeSpan(text string) string {
	text = strings.ReplaceAll(normalizeLineEndings(text), "\n", " ")
	fence := backtickFence(text, 1)
	if strings.HasPrefix(text, "\x60") || strings.HasSuffix(text, "\x60") ||
		(strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ") && strings.Trim(text, " ") != "") {
		text = " " + text + " "
	}
	return fence + text + fence
}

func isASCIIPunct(r rune) bool {
	return (r >= '!' && r <= '/') || (r >= ':' && r <= '@') || (r >= '[' && r <= '`') || (r >= '{' && r <= '~')
}

func escapeMDText(s string, ctx mdInlineCtx) string {
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	for i, r := range runes {
		switch r {
		case '\\':
			// CommonMark only treats '\' as an escape before ASCII punctuation
			// or a hard line break; leave paths like C:\Users untouched.
			if i+1 < len(runes) && (isASCIIPunct(runes[i+1]) || runes[i+1] == '\n') {
				b.WriteByte('\\')
			}
		case '*', '\x60', '[', ']':
			b.WriteByte('\\')
		case '~':
			if (i+1 < len(runes) && runes[i+1] == '~') || (i > 0 && runes[i-1] == '~') {
				b.WriteByte('\\')
			}
		case '<':
			// Escape only when it could open an HTML tag or autolink.
			if i+1 < len(runes) {
				next := runes[i+1]
				if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || next == '/' || next == '!' || next == '?' {
					b.WriteByte('\\')
				}
			}
		case '>':
			// '>' only triggers a blockquote at the start of a line.
			if i == 0 || runes[i-1] == '\n' {
				b.WriteByte('\\')
			}
		case '|':
			if ctx == mdCtxCell || (i+1 < len(runes) && runes[i+1] == '|') || (i > 0 && runes[i-1] == '|') {
				b.WriteByte('\\')
			}
		case '_':
			prevWord := i > 0 && (unicode.IsLetter(runes[i-1]) || unicode.IsDigit(runes[i-1]))
			nextWord := i+1 < len(runes) && (unicode.IsLetter(runes[i+1]) || unicode.IsDigit(runes[i+1]))
			if !(prevWord && nextWord) {
				b.WriteByte('\\')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
