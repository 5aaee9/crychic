// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"cmp"
	"errors"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxlink"
	"crychic/internal/mxhtml"
)

// EmoteInfo identifies a custom MSC2545 inline emoticon.
type EmoteInfo struct {
	Src       id.ContentURIString
	Shortcode string
	Alt       string
}

// EncodeOptions configures how a rich document is encoded to Matrix content.
type EncodeOptions struct {
	// PlainOnly emits only plain text without HTML formatting or mentions.
	PlainOnly bool
	// ResolveUserDisplayName supplies a display name for user mentions whose
	// label is empty or that were typed as bare @user:server text.
	ResolveUserDisplayName func(uid id.UserID) string
	// ResolveEmote resolves bare :shortcode: tokens typed in plain text into
	// custom emotes when unambiguous.
	ResolveEmote func(shortcode string) (EmoteInfo, bool)
	// ClaimedEmote reports whether shortcode is claimed by custom emote packs
	// (even when ambiguous across packs) and must not fall back to a standard
	// Unicode emoji.
	ClaimedEmote func(shortcode string) bool
	// ExpandUnicodeEmoji converts unclaimed :shortcode: tokens in plain text
	// into Unicode emoji glyphs.
	ExpandUnicodeEmoji func(shortcode string) (string, bool)
}

const maxTableSpan = 100

// EncodeMatrix serializes doc into a Matrix m.text message payload with plain
// fallback Body, Matrix HTML FormattedBody (omitted for unformatted text), and
// structured m.mentions.
func EncodeMatrix(doc *richeditor.Node, opts EncodeOptions) *event.MessageEventContent {
	blocks := trimEmptyEdgeBlocks(doc)
	if len(blocks) == 0 {
		return &event.MessageEventContent{MsgType: event.MsgText}
	}

	enc := &matrixEncoder{
		opts:     opts,
		seenUser: map[id.UserID]struct{}{},
	}
	body := enc.plainBlocks(blocks)
	if opts.PlainOnly {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    body,
		}
	}

	var htmlBuf strings.Builder
	if len(blocks) == 1 && blocks[0].Type.Name == "paragraph" {
		enc.htmlInlineRun(&htmlBuf, blocks[0].Content.Content)
	} else {
		enc.htmlBlocks(&htmlBuf, blocks)
	}

	out := &event.MessageEventContent{
		MsgType: event.MsgText,
		Body:    body,
	}
	if enc.rich {
		out.Format = event.FormatHTML
		out.FormattedBody = htmlBuf.String()
	}
	if len(enc.mentioned) > 0 || enc.roomMention {
		out.Mentions = &event.Mentions{
			UserIDs: enc.mentioned,
			Room:    enc.roomMention,
		}
	}
	return out
}

// IsBlankDoc reports whether doc contains no visible text or leaf nodes.
func IsBlankDoc(doc *richeditor.Node) bool {
	return len(trimEmptyEdgeBlocks(doc)) == 0
}

func trimEmptyEdgeBlocks(doc *richeditor.Node) []*richeditor.Node {
	if doc == nil || doc.ChildCount() == 0 {
		return nil
	}
	blocks := doc.Content.Content
	start := 0
	for start < len(blocks) && isBlankParagraph(blocks[start]) {
		start++
	}
	end := len(blocks)
	for end > start && isBlankParagraph(blocks[end-1]) {
		end--
	}
	return blocks[start:end]
}

func isBlankParagraph(n *richeditor.Node) bool {
	if n == nil || n.Type.Name != "paragraph" {
		return false
	}
	for _, c := range n.Content.Content {
		if c.IsText() {
			if strings.TrimSpace(c.Text) != "" {
				return false
			}
			continue
		}
		if c.Type.Name == "hardBreak" {
			continue
		}
		return false
	}
	return true
}

type matrixEncoder struct {
	opts        EncodeOptions
	rich        bool
	seenUser    map[id.UserID]struct{}
	mentioned   []id.UserID
	roomMention bool
}

func (e *matrixEncoder) addUserMention(uid id.UserID) {
	if uid == "" {
		return
	}
	if _, dup := e.seenUser[uid]; dup {
		return
	}
	e.seenUser[uid] = struct{}{}
	e.mentioned = append(e.mentioned, uid)
}

func (e *matrixEncoder) resolveUserName(uid id.UserID, explicit string) string {
	if label := strings.TrimSpace(explicit); label != "" {
		return label
	}
	if e.opts.ResolveUserDisplayName != nil {
		if label := strings.TrimSpace(e.opts.ResolveUserDisplayName(uid)); label != "" {
			return label
		}
	}
	return string(uid)
}

func (e *matrixEncoder) plainBlocks(blocks []*richeditor.Node) string {
	var parts []string
	for _, b := range blocks {
		if s := e.plainBlock(b); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (e *matrixEncoder) plainBlock(n *richeditor.Node) string {
	switch n.Type.Name {
	case "paragraph", "heading":
		return e.plainInlineRun(n.Content.Content)
	case "blockquote":
		inner := e.plainBlocks(n.Content.Content)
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
		return e.plainList(n)
	case "table":
		return e.plainTable(n)
	case "details":
		var parts []string
		if n.ChildCount() > 0 {
			if s := e.plainInlineRun(n.Child(0).Content.Content); s != "" {
				parts = append(parts, s)
			}
		}
		if n.ChildCount() > 1 {
			if s := e.plainBlocks(n.Child(1).Content.Content); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n\n")
	default:
		if n.IsTextblock() {
			return e.plainInlineRun(n.Content.Content)
		}
		return e.plainBlocks(n.Content.Content)
	}
}

func (e *matrixEncoder) plainList(n *richeditor.Node) string {
	start := 1
	if n.Type.Name == "orderedList" {
		if _, ok := n.Attrs["start"]; ok {
			start = max(int(n.AttrNum("start")), 0)
		}
	}
	var lines []string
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
		body := e.plainBlocks(item.Content.Content)
		indent := strings.Repeat(" ", len(prefix))
		for j, line := range strings.Split(body, "\n") {
			if j == 0 {
				lines = append(lines, prefix+line)
			} else if line == "" {
				lines = append(lines, "")
			} else {
				lines = append(lines, indent+line)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func (e *matrixEncoder) plainTable(n *richeditor.Node) string {
	var rows []string
	for _, row := range n.Content.Content {
		cells := make([]string, 0, row.ChildCount())
		for _, cell := range row.Content.Content {
			text := strings.ReplaceAll(e.plainBlocks(cell.Content.Content), "\n", " ")
			cells = append(cells, text)
		}
		rows = append(rows, strings.Join(cells, "\t"))
	}
	return strings.Join(rows, "\n")
}

func (e *matrixEncoder) plainInlineRun(nodes []*richeditor.Node) string {
	var b strings.Builder
	for i := 0; i < len(nodes); {
		n := nodes[i]
		if sp := findMark(n.Marks, MarkSpoiler); sp != nil && !e.opts.PlainOnly {
			j := i + 1
			for j < len(nodes) && markEq(findMark(nodes[j].Marks, MarkSpoiler), sp) {
				j++
			}
			var inner strings.Builder
			for k := i; k < j; k++ {
				e.writePlainInline(&inner, nodes[k])
			}
			if reason := strings.TrimSpace(attrStr(sp.Attrs, "reason")); reason != "" {
				b.WriteString("||" + reason + "|" + inner.String() + "||")
			} else {
				b.WriteString("||" + inner.String() + "||")
			}
			i = j
			continue
		}
		if lm := findMark(n.Marks, "link"); lm != nil {
			j := i + 1
			for j < len(nodes) && markEq(findMark(nodes[j].Marks, "link"), lm) {
				j++
			}
			var inner strings.Builder
			for k := i; k < j; k++ {
				e.writePlainInline(&inner, nodes[k])
			}
			text := inner.String()
			href := strings.TrimSpace(attrStr(lm.Attrs, "href"))
			if !e.opts.PlainOnly && href != "" && IsSafeLinkURL(href) && text != href && "https://"+text != href && "mailto:"+text != href {
				b.WriteString(text + " (" + href + ")")
			} else {
				b.WriteString(text)
			}
			i = j
			continue
		}
		e.writePlainInline(&b, n)
		i++
	}
	return b.String()
}

func (e *matrixEncoder) writePlainInline(b *strings.Builder, n *richeditor.Node) {
	switch {
	case n.IsText():
		text := n.Text
		if !e.opts.PlainOnly && findMark(n.Marks, "code") == nil && findMark(n.Marks, "link") == nil {
			text = e.expandPlainTextShortcodes(text)
		}
		b.WriteString(text)
	case n.Type.Name == "hardBreak":
		b.WriteByte('\n')
	case n.Type.Name == NodeMathInline:
		b.WriteString("$" + n.AttrStr("tex") + "$")
	case n.Type.Name == NodeMention:
		idStr := n.AttrStr("id")
		if idStr == "@room" {
			b.WriteString("@room")
			return
		}
		b.WriteString(e.resolveUserName(id.UserID(idStr), n.AttrStr("label")))
	case n.Type.Name == NodeRoomMention:
		b.WriteString(roomMentionFallback(n))
	case n.Type.Name == NodeCustomEmote:
		b.WriteString(emoteShortcodeToken(n))
	case n.Type.Spec.LeafText != nil:
		b.WriteString(n.Type.Spec.LeafText(n))
	}
}

func (e *matrixEncoder) expandPlainTextShortcodes(text string) string {
	if !strings.Contains(text, ":") || (e.opts.ResolveEmote == nil && e.opts.ExpandUnicodeEmoji == nil) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	n := len(text)
	prevWasEmoji := false
	for i := 0; i < n; {
		ch := text[i]
		if ch == '@' && (i == 0 || isMentionBoundaryBefore(text[i-1])) {
			if isRoomMentionAt(text[i:]) {
				b.WriteString("@room")
				prevWasEmoji = false
				i += len("@room")
				continue
			}
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.User != "" {
				b.WriteString(seg.Text)
				prevWasEmoji = false
				i += len(seg.Text)
				continue
			}
		}
		if ch == '#' && (i == 0 || mxlink.IsBoundaryBefore(text[i-1])) {
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.Room != "" {
				b.WriteString(seg.Text)
				prevWasEmoji = false
				i += len(seg.Text)
				continue
			}
		}
		if ch == ':' {
			if end := shortcodeEnd(text, i); end > 0 {
				sc := text[i+1 : end]
				if e.opts.ResolveEmote != nil {
					if em, ok := e.opts.ResolveEmote(sc); ok && IsValidMXC(string(em.Src)) {
						tok := strings.Trim(strings.TrimSpace(em.Shortcode), ":")
						if tok == "" {
							tok = sc
						}
						b.WriteString(":" + tok + ":")
						prevWasEmoji = true
						i = end + 1
						continue
					}
				}
				if e.opts.ClaimedEmote != nil && e.opts.ClaimedEmote(sc) {
					b.WriteString(text[i : end+1])
					prevWasEmoji = false
					i = end + 1
					continue
				}
				if e.opts.ExpandUnicodeEmoji != nil {
					prevOK := i == 0 || prevWasEmoji || !isShortcodeBeforeNeighbor(text[i-1])
					nextOK := end+1 == n || !isShortcodeAfterNeighbor(text[end+1])
					if prevOK && nextOK {
						if glyph, ok := e.opts.ExpandUnicodeEmoji(sc); ok {
							b.WriteString(glyph)
							prevWasEmoji = true
							i = end + 1
							continue
						}
					}
				}
			}
		}
		b.WriteByte(ch)
		prevWasEmoji = false
		i++
	}
	return b.String()
}

func (e *matrixEncoder) htmlBlocks(b *strings.Builder, blocks []*richeditor.Node) {
	for i, blk := range blocks {
		if i > 0 {
			b.WriteByte('\n')
		}
		e.htmlBlock(b, blk)
	}
}

func (e *matrixEncoder) htmlBlock(b *strings.Builder, n *richeditor.Node) {
	switch n.Type.Name {
	case "paragraph":
		b.WriteString("<p>")
		e.htmlInlineRun(b, n.Content.Content)
		b.WriteString("</p>")
	case "heading":
		e.rich = true
		level := min(max(int(n.AttrNum("level")), 1), 6)
		tag := "h" + strconv.Itoa(level)
		b.WriteString("<" + tag + ">")
		e.htmlInlineRun(b, n.Content.Content)
		b.WriteString("</" + tag + ">")
	case "blockquote":
		e.rich = true
		b.WriteString("<blockquote>\n")
		e.htmlBlocks(b, n.Content.Content)
		b.WriteString("\n</blockquote>")
	case "codeBlock":
		e.rich = true
		lang := sanitizeCodeLanguage(n.AttrStr("language"))
		if lang != "" {
			fmt.Fprintf(b, "<pre><code class=\"language-%s\">", html.EscapeString(lang))
		} else {
			b.WriteString("<pre><code>")
		}
		b.WriteString(html.EscapeString(n.TextContent()))
		b.WriteString("</code></pre>")
	case "horizontalRule":
		e.rich = true
		b.WriteString("<hr/>")
	case NodeMathBlock:
		e.rich = true
		b.WriteString(mxhtml.Formula(n.AttrStr("tex"), true))
	case "bulletList":
		e.rich = true
		b.WriteString("<ul>\n")
		for _, item := range n.Content.Content {
			e.htmlListItem(b, item, false, false)
		}
		b.WriteString("</ul>")
	case "orderedList":
		e.rich = true
		start := 1
		if _, ok := n.Attrs["start"]; ok {
			start = max(int(n.AttrNum("start")), 0)
		}
		if start != 1 {
			fmt.Fprintf(b, "<ol start=\"%d\">\n", start)
		} else {
			b.WriteString("<ol>\n")
		}
		for _, item := range n.Content.Content {
			e.htmlListItem(b, item, false, false)
		}
		b.WriteString("</ol>")
	case "taskList":
		e.rich = true
		b.WriteString("<ul>\n")
		for _, item := range n.Content.Content {
			checked, _ := item.Attrs["checked"].(bool)
			e.htmlListItem(b, item, true, checked)
		}
		b.WriteString("</ul>")
	case "table":
		e.rich = true
		e.htmlTable(b, n)
	case "details":
		e.rich = true
		b.WriteString("<details>")
		if n.ChildCount() > 0 {
			b.WriteString("<summary>")
			e.htmlInlineRun(b, n.Child(0).Content.Content)
			b.WriteString("</summary>")
		}
		if n.ChildCount() > 1 {
			e.htmlBlocks(b, n.Child(1).Content.Content)
		}
		b.WriteString("</details>")
	default:
		if n.IsTextblock() {
			b.WriteString("<p>")
			e.htmlInlineRun(b, n.Content.Content)
			b.WriteString("</p>")
		} else {
			e.htmlBlocks(b, n.Content.Content)
		}
	}
}

func (e *matrixEncoder) htmlListItem(b *strings.Builder, item *richeditor.Node, task, checked bool) {
	b.WriteString("<li>")
	if task {
		if checked {
			b.WriteString("<input type=\"checkbox\" checked disabled/> ")
		} else {
			b.WriteString("<input type=\"checkbox\" disabled/> ")
		}
	}
	if item.ChildCount() == 1 && item.FirstChild().Type.Name == "paragraph" {
		e.htmlInlineRun(b, item.FirstChild().Content.Content)
	} else {
		e.htmlBlocks(b, item.Content.Content)
	}
	b.WriteString("</li>\n")
}

func (e *matrixEncoder) htmlTable(b *strings.Builder, n *richeditor.Node) {
	b.WriteString("<table>")
	rows := n.Content.Content
	headEnd := 0
	for headEnd < len(rows) && isHeaderRow(rows[headEnd]) {
		headEnd++
	}
	if headEnd > 0 {
		b.WriteString("<thead>")
		for _, row := range rows[:headEnd] {
			e.htmlTableRow(b, row)
		}
		b.WriteString("</thead>")
	}
	if headEnd < len(rows) {
		b.WriteString("<tbody>")
		for _, row := range rows[headEnd:] {
			e.htmlTableRow(b, row)
		}
		b.WriteString("</tbody>")
	}
	b.WriteString("</table>")
}

func isHeaderRow(row *richeditor.Node) bool {
	if row.ChildCount() == 0 {
		return false
	}
	for _, cell := range row.Content.Content {
		if cell.Type.Name != "tableHeader" {
			return false
		}
	}
	return true
}

func (e *matrixEncoder) htmlTableRow(b *strings.Builder, row *richeditor.Node) {
	b.WriteString("<tr>")
	for _, cell := range row.Content.Content {
		tag := "td"
		if cell.Type.Name == "tableHeader" {
			tag = "th"
		}
		b.WriteString("<" + tag)
		if cs := int(cell.AttrNum("colspan")); cs > 1 {
			fmt.Fprintf(b, " colspan=\"%d\"", min(cs, maxTableSpan))
		}
		if rs := int(cell.AttrNum("rowspan")); rs > 1 {
			fmt.Fprintf(b, " rowspan=\"%d\"", min(rs, maxTableSpan))
		}
		b.WriteString(">")
		if cell.ChildCount() == 1 && cell.FirstChild().Type.Name == "paragraph" {
			e.htmlInlineRun(b, cell.FirstChild().Content.Content)
		} else {
			e.htmlBlocks(b, cell.Content.Content)
		}
		b.WriteString("</" + tag + ">")
	}
	b.WriteString("</tr>")
}

// matrixMarkOrder defines consistent nesting from outermost to innermost.
var matrixMarkOrder = map[string]int{
	MarkSpoiler:   10,
	"link":        20,
	"bold":        30,
	"italic":      40,
	"underline":   50,
	"strike":      60,
	"subscript":   70,
	"superscript": 80,
	"code":        90,
}

func orderedSafeMarks(marks []*richeditor.Mark) []*richeditor.Mark {
	if len(marks) == 0 {
		return nil
	}
	var out []*richeditor.Mark
	for _, m := range marks {
		if _, ok := matrixMarkOrder[m.Type.Name]; !ok {
			continue
		}
		if m.Type.Name == "link" {
			href := strings.TrimSpace(attrStr(m.Attrs, "href"))
			if _, isMX := mxlink.Parse(href); !isMX && !IsSafeLinkURL(href) {
				continue
			}
		}
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b *richeditor.Mark) int {
		return cmp.Compare(matrixMarkOrder[a.Type.Name], matrixMarkOrder[b.Type.Name])
	})
	return out
}

func (e *matrixEncoder) htmlInlineRun(b *strings.Builder, nodes []*richeditor.Node) {
	var open []*richeditor.Mark
	closeTo := func(keep int) {
		for i := len(open) - 1; i >= keep; i-- {
			writeMarkClose(b, open[i])
		}
		open = open[:keep]
	}

	for _, n := range nodes {
		want := orderedSafeMarks(n.Marks)
		if len(want) > 0 {
			e.rich = true
		}
		common := 0
		for common < len(open) && common < len(want) && markEq(open[common], want[common]) {
			common++
		}
		closeTo(common)
		for i := common; i < len(want); i++ {
			writeMarkOpen(b, want[i])
			open = append(open, want[i])
		}
		e.writeHTMLInlineLeaf(b, n, want)
	}
	closeTo(0)
}

func writeMarkOpen(b *strings.Builder, m *richeditor.Mark) {
	switch m.Type.Name {
	case MarkSpoiler:
		if reason := strings.TrimSpace(attrStr(m.Attrs, "reason")); reason != "" {
			fmt.Fprintf(b, "<span data-mx-spoiler=\"%s\">", html.EscapeString(reason))
		} else {
			b.WriteString("<span data-mx-spoiler>")
		}
	case "link":
		href := strings.TrimSpace(attrStr(m.Attrs, "href"))
		fmt.Fprintf(b, "<a href=\"%s\">", html.EscapeString(href))
	case "bold":
		b.WriteString("<strong>")
	case "italic":
		b.WriteString("<em>")
	case "underline":
		b.WriteString("<u>")
	case "strike":
		b.WriteString("<del>")
	case "subscript":
		b.WriteString("<sub>")
	case "superscript":
		b.WriteString("<sup>")
	case "code":
		b.WriteString("<code>")
	}
}

func writeMarkClose(b *strings.Builder, m *richeditor.Mark) {
	switch m.Type.Name {
	case MarkSpoiler:
		b.WriteString("</span>")
	case "link":
		b.WriteString("</a>")
	case "bold":
		b.WriteString("</strong>")
	case "italic":
		b.WriteString("</em>")
	case "underline":
		b.WriteString("</u>")
	case "strike":
		b.WriteString("</del>")
	case "subscript":
		b.WriteString("</sub>")
	case "superscript":
		b.WriteString("</sup>")
	case "code":
		b.WriteString("</code>")
	}
}

func (e *matrixEncoder) writeHTMLInlineLeaf(b *strings.Builder, n *richeditor.Node, activeMarks []*richeditor.Mark) {
	switch {
	case n.IsText():
		inCode := findMark(activeMarks, "code") != nil
		inLink := findMark(activeMarks, "link") != nil
		if inCode || inLink {
			b.WriteString(html.EscapeString(n.Text))
			return
		}
		e.writeHTMLPlainText(b, n.Text)
	case n.Type.Name == "hardBreak":
		b.WriteString("<br/>")
	case n.Type.Name == NodeMathInline:
		e.rich = true
		b.WriteString(mxhtml.Formula(n.AttrStr("tex"), false))
	case n.Type.Name == NodeMention:
		idStr := n.AttrStr("id")
		if idStr == "@room" {
			e.roomMention = true
			b.WriteString("@room")
			return
		}
		e.rich = true
		uid := id.UserID(idStr)
		e.addUserMention(uid)
		label := e.resolveUserName(uid, n.AttrStr("label"))
		href := uid.URI().MatrixToURL()
		fmt.Fprintf(b, "<a href=\"%s\">%s</a>", html.EscapeString(href), html.EscapeString(label))
	case n.Type.Name == NodeRoomMention:
		e.rich = true
		href := roomMentionURL(n)
		label := cmp.Or(strings.TrimSpace(n.AttrStr("label")), n.AttrStr("target"))
		if href != "" {
			fmt.Fprintf(b, "<a href=\"%s\">%s</a>", html.EscapeString(href), html.EscapeString(label))
		} else {
			b.WriteString(html.EscapeString(label))
		}
	case n.Type.Name == NodeCustomEmote:
		e.rich = true
		writeCustomEmoteHTML(b, EmoteInfo{
			Src:       id.ContentURIString(n.AttrStr("src")),
			Shortcode: n.AttrStr("shortcode"),
			Alt:       n.AttrStr("alt"),
		})
	case n.Type.Spec.LeafText != nil:
		b.WriteString(html.EscapeString(n.Type.Spec.LeafText(n)))
	}
}

func writeCustomEmoteHTML(b *strings.Builder, em EmoteInfo) {
	sc := strings.Trim(strings.TrimSpace(em.Shortcode), ":")
	alt := strings.TrimSpace(em.Alt)
	if alt == "" {
		alt = sc
	}
	b.WriteString("<img data-mx-emoticon height=\"32\" src=\"")
	b.WriteString(html.EscapeString(string(em.Src)))
	b.WriteString("\" alt=\"")
	b.WriteString(html.EscapeString(alt))
	b.WriteString("\" title=\"")
	b.WriteString(html.EscapeString(sc))
	b.WriteString("\"/>")
}

// writeHTMLPlainText escapes plain text while expanding bare @room,
// @user:server, #alias:server, and :shortcode: tokens typed directly without
// picking an autocomplete entry.
func (e *matrixEncoder) writeHTMLPlainText(b *strings.Builder, text string) {
	n := len(text)
	prevWasEmoji := false
	for i := 0; i < n; {
		ch := text[i]
		if ch == '@' && (i == 0 || isMentionBoundaryBefore(text[i-1])) {
			if isRoomMentionAt(text[i:]) {
				e.roomMention = true
				b.WriteString("@room")
				prevWasEmoji = false
				i += len("@room")
				continue
			}
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.User != "" {
				e.rich = true
				e.addUserMention(seg.User)
				label := e.resolveUserName(seg.User, "")
				href := seg.User.URI().MatrixToURL()
				fmt.Fprintf(b, "<a href=\"%s\">%s</a>", html.EscapeString(href), html.EscapeString(label))
				prevWasEmoji = false
				i += len(seg.Text)
				continue
			}
		}
		if ch == '#' && (i == 0 || mxlink.IsBoundaryBefore(text[i-1])) {
			if seg, ok := mxlink.BareRefAt(text[i:]); ok && seg.Room != "" {
				e.rich = true
				href := id.RoomAlias(seg.Room).URI().MatrixToURL()
				fmt.Fprintf(b, "<a href=\"%s\">%s</a>", html.EscapeString(href), html.EscapeString(seg.Room))
				prevWasEmoji = false
				i += len(seg.Text)
				continue
			}
		}
		if ch == ':' && (e.opts.ResolveEmote != nil || e.opts.ExpandUnicodeEmoji != nil) {
			if end := shortcodeEnd(text, i); end > 0 {
				sc := text[i+1 : end]
				if e.opts.ResolveEmote != nil {
					if em, ok := e.opts.ResolveEmote(sc); ok && IsValidMXC(string(em.Src)) {
						e.rich = true
						if em.Shortcode == "" {
							em.Shortcode = sc
						}
						writeCustomEmoteHTML(b, em)
						prevWasEmoji = true
						i = end + 1
						continue
					}
				}
				if e.opts.ClaimedEmote != nil && e.opts.ClaimedEmote(sc) {
					b.WriteString(html.EscapeString(text[i : end+1]))
					prevWasEmoji = false
					i = end + 1
					continue
				}
				if e.opts.ExpandUnicodeEmoji != nil {
					prevOK := i == 0 || prevWasEmoji || !isShortcodeBeforeNeighbor(text[i-1])
					nextOK := end+1 == n || !isShortcodeAfterNeighbor(text[end+1])
					if prevOK && nextOK {
						if glyph, ok := e.opts.ExpandUnicodeEmoji(sc); ok {
							b.WriteString(html.EscapeString(glyph))
							prevWasEmoji = true
							i = end + 1
							continue
						}
					}
				}
			}
		}
		j := i + 1
		for j < n && text[j] != '@' && text[j] != '#' && text[j] != ':' {
			j++
		}
		b.WriteString(html.EscapeString(text[i:j]))
		prevWasEmoji = false
		i = j
	}
}

// DecodeMatrix parses a Matrix message, topic, or bio into a richeditor
// document. When formattedBody is non-empty, Matrix HTML is parsed into rich
// blocks, marks, formulas, spoilers, mentions, and custom emotes; otherwise
// body is loaded as literal plain text.
func DecodeMatrix(s *richeditor.Schema, body, formattedBody string) (*richeditor.Node, error) {
	if s == nil {
		return nil, errors.New("mxrich: nil schema")
	}
	if strings.TrimSpace(formattedBody) == "" {
		return decodePlainText(s, body), nil
	}
	nodes, ok := parseHTMLFragment(formattedBody)
	if !ok {
		return decodePlainText(s, body), nil
	}
	d := &matrixHTMLDecoder{s: s}
	blocks := d.blocksFromNodes(nodes, nil)
	if len(blocks) == 0 {
		return s.TopNode.CreateAndFill(nil, nil, nil), nil
	}
	doc := s.TopNode.CreateAndFill(nil, richeditor.FragmentFrom(blocks...), nil)
	if doc == nil {
		return decodePlainText(s, body), nil
	}
	return doc, nil
}

func decodePlainText(s *richeditor.Schema, text string) *richeditor.Node {
	text = normalizeLineEndings(text)
	if text == "" {
		return s.TopNode.CreateAndFill(nil, nil, nil)
	}
	paraType := s.Nodes["paragraph"]
	brType := s.Nodes["hardBreak"]
	chunks := strings.Split(text, "\n\n")
	blocks := make([]*richeditor.Node, 0, len(chunks))
	for _, chunk := range chunks {
		lines := strings.Split(chunk, "\n")
		var inlines []*richeditor.Node
		for i, line := range lines {
			if i > 0 && brType != nil {
				inlines = append(inlines, brType.Create(nil, nil, nil))
			}
			if line != "" {
				inlines = append(inlines, s.Text(line))
			}
		}
		blocks = append(blocks, paraType.Create(nil, richeditor.FragmentFrom(inlines...), nil))
	}
	if doc := s.TopNode.CreateAndFill(nil, richeditor.FragmentFrom(blocks...), nil); doc != nil {
		return doc
	}
	return s.TopNode.CreateAndFill(nil, nil, nil)
}

type matrixHTMLDecoder struct {
	s *richeditor.Schema
}

func (d *matrixHTMLDecoder) makeBlock(name string, attrs richeditor.Attrs, kids ...*richeditor.Node) *richeditor.Node {
	t := d.s.Nodes[name]
	if t == nil {
		return nil
	}
	frag := richeditor.FragmentFrom(compactNonNil(kids)...)
	if t.ValidContent(frag) {
		return t.Create(attrs, frag, nil)
	}
	return t.CreateAndFill(attrs, frag, nil)
}

func (d *matrixHTMLDecoder) blocks(parent *nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	var children []*nethtml.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		children = append(children, c)
	}
	return d.blocksFromNodes(children, marks)
}

func (d *matrixHTMLDecoder) blocksFromNodes(nodes []*nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	var out []*richeditor.Node
	var run []*richeditor.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		if !isBlankInlineSlice(run) {
			if p := d.makeBlock("paragraph", nil, run...); p != nil {
				out = append(out, p)
			}
		}
		run = nil
	}
	for _, c := range nodes {
		if isIgnoredHTMLElement(c) {
			continue
		}
		if c.Type == nethtml.TextNode || (c.Type == nethtml.ElementNode && isInlineHTMLTag(c)) {
			run = append(run, d.inlineOf(c, marks)...)
			continue
		}
		if c.Type != nethtml.ElementNode {
			continue
		}
		flush()
		out = append(out, d.blockElement(c, marks)...)
	}
	flush()
	return compactNonNil(out)
}

func (d *matrixHTMLDecoder) blockElement(n *nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	switch strings.ToLower(n.Data) {
	case "div":
		if tex := strings.TrimSpace(htmlAttr(n, "data-mx-maths")); tex != "" {
			if t := d.s.Nodes[NodeMathBlock]; t != nil {
				return []*richeditor.Node{t.Create(richeditor.Attrs{"tex": tex}, nil, nil)}
			}
		}
		return d.blocks(n, marks)
	case "p":
		inlines := d.inlineChildren(n, marks)
		return []*richeditor.Node{d.makeBlock("paragraph", nil, inlines...)}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(n.Data[1] - '0')
		return []*richeditor.Node{d.makeBlock("heading", richeditor.Attrs{"level": level}, d.inlineChildren(n, marks)...)}
	case "blockquote":
		kids := d.blocks(n, marks)
		if len(kids) == 0 {
			kids = []*richeditor.Node{d.makeBlock("paragraph", nil)}
		}
		return []*richeditor.Node{d.makeBlock("blockquote", nil, kids...)}
	case "pre":
		return []*richeditor.Node{d.decodeCodeBlock(n)}
	case "hr":
		if t := d.s.Nodes["horizontalRule"]; t != nil {
			return []*richeditor.Node{t.Create(nil, nil, nil)}
		}
		return nil
	case "ul", "ol":
		return d.decodeList(n, marks)
	case "table":
		if d.s.Nodes["table"] != nil {
			if tbl := d.decodeTable(n, marks); tbl != nil {
				return []*richeditor.Node{tbl}
			}
		}
		return d.blocks(n, marks)
	case "details":
		if d.s.Nodes["details"] != nil {
			return []*richeditor.Node{d.decodeDetails(n, marks)}
		}
		return d.blocks(n, marks)
	default:
		return d.blocks(n, marks)
	}
}

func (d *matrixHTMLDecoder) decodeCodeBlock(pre *nethtml.Node) *richeditor.Node {
	var lang string
	codeNode := pre
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && strings.EqualFold(c.Data, "code") {
			codeNode = c
			for cls := range strings.FieldsSeq(htmlAttr(c, "class")) {
				if after, ok := strings.CutPrefix(cls, "language-"); ok {
					lang = sanitizeCodeLanguage(after)
					break
				}
			}
			break
		}
	}
	raw := strings.TrimSuffix(normalizeLineEndings(rawHTMLText(codeNode)), "\n")
	var attrs richeditor.Attrs
	if lang != "" {
		attrs = richeditor.Attrs{"language": lang}
	}
	var kids []*richeditor.Node
	if raw != "" {
		kids = []*richeditor.Node{d.s.Text(raw)}
	}
	return d.makeBlock("codeBlock", attrs, kids...)
}

func (d *matrixHTMLDecoder) decodeList(n *nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	ordered := strings.EqualFold(n.Data, "ol")
	tiptapTask := htmlAttr(n, "data-type") == "taskList"
	hasTaskSchema := d.s.Nodes["taskList"] != nil && d.s.Nodes["taskItem"] != nil

	var out []*richeditor.Node
	var run []*richeditor.Node
	runIsTask := false
	flush := func() {
		if len(run) == 0 {
			return
		}
		switch {
		case runIsTask && hasTaskSchema:
			out = append(out, d.makeBlock("taskList", nil, run...))
		case ordered:
			var attrs richeditor.Attrs
			if s := strings.TrimSpace(htmlAttr(n, "start")); s != "" {
				if v, err := strconv.Atoi(s); err == nil && v >= 0 && v != 1 {
					attrs = richeditor.Attrs{"start": v}
				}
			}
			out = append(out, d.makeBlock("orderedList", attrs, run...))
		default:
			out = append(out, d.makeBlock("bulletList", nil, run...))
		}
		run = nil
	}

	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != nethtml.ElementNode || !strings.EqualFold(c.Data, "li") {
			continue
		}
		isTask := false
		checked := false
		var box *nethtml.Node
		if hasTaskSchema && !ordered {
			if tiptapTask || htmlAttr(c, "data-type") == "taskItem" {
				isTask = true
				checked = htmlAttr(c, "data-checked") == "true"
			} else if cb := leadingTaskCheckbox(c); cb != nil {
				isTask = true
				_, checked = htmlAttrExists(cb, "checked")
				box = cb
			}
		}
		if isTask != runIsTask {
			flush()
			runIsTask = isTask
		}
		if box != nil && box.Parent != nil {
			parent := box.Parent
			next := box.NextSibling
			parent.RemoveChild(box)
			if next != nil && next.Type == nethtml.TextNode {
				next.Data = strings.TrimLeft(next.Data, " \t")
			}
		}
		kids := d.blocks(c, marks)
		if len(kids) == 0 || kids[0].Type.Name != "paragraph" {
			kids = append([]*richeditor.Node{d.makeBlock("paragraph", nil)}, kids...)
		}
		if isTask {
			run = append(run, d.makeBlock("taskItem", richeditor.Attrs{"checked": checked}, kids...))
		} else {
			run = append(run, d.makeBlock("listItem", nil, kids...))
		}
	}
	flush()
	return compactNonNil(out)
}

func leadingTaskCheckbox(li *nethtml.Node) *nethtml.Node {
	first := func(parent *nethtml.Node) *nethtml.Node {
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == nethtml.TextNode && strings.TrimSpace(c.Data) == "" {
				continue
			}
			return c
		}
		return nil
	}
	c := first(li)
	if c != nil && c.Type == nethtml.ElementNode && strings.EqualFold(c.Data, "p") {
		c = first(c)
	}
	if c == nil || c.Type != nethtml.ElementNode || !strings.EqualFold(c.Data, "input") {
		return nil
	}
	if !strings.EqualFold(htmlAttr(c, "type"), "checkbox") {
		return nil
	}
	return c
}

func (d *matrixHTMLDecoder) decodeTable(n *nethtml.Node, marks []*richeditor.Mark) *richeditor.Node {
	var rows []*richeditor.Node
	var walk func(p *nethtml.Node)
	walk = func(p *nethtml.Node) {
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != nethtml.ElementNode {
				continue
			}
			if !strings.EqualFold(c.Data, "tr") {
				walk(c)
				continue
			}
			var cells []*richeditor.Node
			for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
				if cell.Type != nethtml.ElementNode {
					continue
				}
				tag := strings.ToLower(cell.Data)
				if tag != "td" && tag != "th" {
					continue
				}
				name := "tableCell"
				if tag == "th" {
					name = "tableHeader"
				}
				attrs := richeditor.Attrs{}
				if v, err := strconv.Atoi(strings.TrimSpace(htmlAttr(cell, "colspan"))); err == nil && v > 1 {
					attrs["colspan"] = min(v, maxTableSpan)
				}
				if v, err := strconv.Atoi(strings.TrimSpace(htmlAttr(cell, "rowspan"))); err == nil && v > 1 {
					attrs["rowspan"] = min(v, maxTableSpan)
				}
				kids := d.blocks(cell, marks)
				if len(kids) == 0 {
					kids = []*richeditor.Node{d.makeBlock("paragraph", nil)}
				}
				if cellNode := d.makeBlock(name, attrs, kids...); cellNode != nil {
					cells = append(cells, cellNode)
				}
			}
			if len(cells) > 0 {
				if rowNode := d.makeBlock("tableRow", nil, cells...); rowNode != nil {
					rows = append(rows, rowNode)
				}
			}
		}
	}
	walk(n)
	if len(rows) == 0 {
		return nil
	}
	return d.makeBlock("table", nil, rows...)
}

func (d *matrixHTMLDecoder) decodeDetails(n *nethtml.Node, marks []*richeditor.Mark) *richeditor.Node {
	var summaryInlines []*richeditor.Node
	var bodyRaw []*nethtml.Node
	foundSummary := false
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !foundSummary && c.Type == nethtml.ElementNode && strings.EqualFold(c.Data, "summary") {
			summaryInlines = d.inlineChildren(c, marks)
			foundSummary = true
			continue
		}
		bodyRaw = append(bodyRaw, c)
	}
	contentNodes := d.blocksFromNodes(bodyRaw, marks)
	if len(contentNodes) == 0 {
		contentNodes = []*richeditor.Node{d.makeBlock("paragraph", nil)}
	}
	summary := d.makeBlock("detailsSummary", nil, summaryInlines...)
	content := d.makeBlock("detailsContent", nil, contentNodes...)
	return d.makeBlock("details", richeditor.Attrs{"open": true}, summary, content)
}

func (d *matrixHTMLDecoder) inlineChildren(parent *nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	var out []*richeditor.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		out = append(out, d.inlineOf(c, marks)...)
	}
	return out
}

func (d *matrixHTMLDecoder) inlineOf(n *nethtml.Node, marks []*richeditor.Mark) []*richeditor.Node {
	if isIgnoredHTMLElement(n) {
		return nil
	}
	if n.Type == nethtml.TextNode {
		text := collapseHTMLText(n.Data)
		if text == "" {
			return nil
		}
		return []*richeditor.Node{d.s.Text(text, marks...)}
	}
	if n.Type != nethtml.ElementNode {
		return nil
	}
	switch strings.ToLower(n.Data) {
	case "br":
		if t := d.s.Nodes["hardBreak"]; t != nil {
			return []*richeditor.Node{t.Create(nil, nil, marks)}
		}
		return nil
	case "b", "strong":
		return d.inlineChildren(n, d.withMark(marks, "bold", nil))
	case "i", "em":
		return d.inlineChildren(n, d.withMark(marks, "italic", nil))
	case "s", "del", "strike":
		return d.inlineChildren(n, d.withMark(marks, "strike", nil))
	case "u":
		return d.inlineChildren(n, d.withMark(marks, "underline", nil))
	case "code":
		return d.inlineChildren(n, d.withMark(marks, "code", nil))
	case "sub":
		return d.inlineChildren(n, d.withMark(marks, "subscript", nil))
	case "sup":
		return d.inlineChildren(n, d.withMark(marks, "superscript", nil))
	case "span":
		if tex := strings.TrimSpace(htmlAttr(n, "data-mx-maths")); tex != "" {
			if t := d.s.Nodes[NodeMathInline]; t != nil {
				return []*richeditor.Node{t.Create(richeditor.Attrs{"tex": tex}, nil, marks)}
			}
		}
		if reason, hasSpoiler := htmlAttrExists(n, "data-mx-spoiler"); hasSpoiler {
			return d.inlineChildren(n, d.withMark(marks, MarkSpoiler, richeditor.Attrs{"reason": strings.TrimSpace(reason)}))
		}
		return d.inlineChildren(n, marks)
	case "a":
		href := strings.TrimSpace(htmlAttr(n, "href"))
		if link, ok := mxlink.Parse(href); ok {
			label := strings.TrimSpace(rawHTMLText(n))
			if link.User != "" {
				if t := d.s.Nodes[NodeMention]; t != nil {
					if label == string(link.User) {
						label = ""
					}
					return []*richeditor.Node{t.Create(richeditor.Attrs{"id": string(link.User), "label": label}, nil, marks)}
				}
			}
			if link.Room != "" {
				if t := d.s.Nodes[NodeRoomMention]; t != nil {
					if label == link.Room {
						label = ""
					}
					return []*richeditor.Node{t.Create(richeditor.Attrs{
						"target":  link.Room,
						"label":   label,
						"eventId": string(link.Event),
						"via":     strings.Join(link.Via, ","),
					}, nil, marks)}
				}
			}
		}
		if IsSafeLinkURL(href) {
			return d.inlineChildren(n, d.withMark(marks, "link", richeditor.Attrs{"href": href}))
		}
		return d.inlineChildren(n, marks)
	case "img":
		if _, isEmote := htmlAttrExists(n, "data-mx-emoticon"); isEmote {
			src := strings.TrimSpace(htmlAttr(n, "src"))
			alt := strings.TrimSpace(htmlAttr(n, "alt"))
			title := strings.TrimSpace(htmlAttr(n, "title"))
			sc := strings.Trim(cmp.Or(title, alt), ":")
			if t := d.s.Nodes[NodeCustomEmote]; t != nil && IsValidMXC(src) {
				return []*richeditor.Node{t.Create(richeditor.Attrs{
					"src":       src,
					"shortcode": sc,
					"alt":       cmp.Or(alt, sc),
				}, nil, marks)}
			}
			fallback := cmp.Or(alt, title)
			if fallback != "" {
				return []*richeditor.Node{d.s.Text(fallback, marks...)}
			}
		}
		return nil
	default:
		return d.inlineChildren(n, marks)
	}
}

func (d *matrixHTMLDecoder) withMark(marks []*richeditor.Mark, name string, attrs richeditor.Attrs) []*richeditor.Mark {
	t := d.s.Marks[name]
	if t == nil {
		return marks
	}
	return t.Create(attrs).AddToSet(marks)
}

func parseHTMLFragment(raw string) ([]*nethtml.Node, bool) {
	nodes, err := nethtml.ParseFragment(strings.NewReader(raw), &nethtml.Node{
		Type:     nethtml.ElementNode,
		Data:     "body",
		DataAtom: atom.Body,
	})
	if err != nil {
		return nil, false
	}
	return nodes, true
}

func isIgnoredHTMLElement(n *nethtml.Node) bool {
	if n.Type != nethtml.ElementNode {
		return false
	}
	switch strings.ToLower(n.Data) {
	case "mx-reply", "script", "style", "noscript", "template", "iframe", "object", "embed":
		return true
	}
	return false
}

func isInlineHTMLTag(n *nethtml.Node) bool {
	if n.Type != nethtml.ElementNode {
		return false
	}
	switch strings.ToLower(n.Data) {
	case "a", "b", "strong", "i", "em", "u", "s", "del", "strike", "code", "mark", "sub", "sup", "span", "br", "font", "abbr", "small", "label", "img":
		return true
	}
	return false
}

func htmlAttr(n *nethtml.Node, key string) string {
	v, _ := htmlAttrExists(n, key)
	return v
}

func htmlAttrExists(n *nethtml.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func rawHTMLText(n *nethtml.Node) string {
	if n.Type == nethtml.TextNode {
		return n.Data
	}
	if n.Type == nethtml.ElementNode && strings.EqualFold(n.Data, "br") {
		return "\n"
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(rawHTMLText(c))
	}
	return b.String()
}

func collapseHTMLText(s string) string {
	if s == "" {
		return ""
	}
	trimmed := strings.Join(strings.Fields(s), " ")
	if trimmed == "" {
		if strings.ContainsAny(s, " \t") {
			return " "
		}
		return ""
	}
	if s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r' {
		trimmed = " " + trimmed
	}
	if last := s[len(s)-1]; last == ' ' || last == '\t' || last == '\n' || last == '\r' {
		trimmed += " "
	}
	return trimmed
}

func isBlankInlineSlice(nodes []*richeditor.Node) bool {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if n.IsText() {
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func compactNonNil(nodes []*richeditor.Node) []*richeditor.Node {
	var out []*richeditor.Node
	for _, n := range nodes {
		if n != nil {
			out = append(out, n)
		}
	}
	return out
}

func findMark(marks []*richeditor.Mark, name string) *richeditor.Mark {
	for _, m := range marks {
		if m.Type.Name == name {
			return m
		}
	}
	return nil
}

func markEq(a, b *richeditor.Mark) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Eq(b)
}

func attrStr(attrs richeditor.Attrs, key string) string {
	v, _ := attrs[key].(string)
	return v
}

func sanitizeCodeLanguage(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '+' || r == '#' || r == '.' {
			b.WriteRune(r)
		} else {
			break
		}
	}
	return b.String()
}

func backtickFence(text string, minLen int) string {
	run := 0
	width := minLen
	for i := range len(text) {
		if text[i] == '\x60' {
			run++
			width = max(width, run+1)
		} else {
			run = 0
		}
	}
	return strings.Repeat("\x60", width)
}

func isMentionBoundaryBefore(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '(', '[', '"', '\'':
		return true
	}
	return false
}

func isRoomMentionAt(s string) bool {
	if !strings.HasPrefix(s, "@room") {
		return false
	}
	if len(s) == len("@room") {
		return true
	}
	switch s[len("@room")] {
	case ' ', '\t', '\n', '\r', '.', ',', ';', '!', '?', ')', ']', '"', '\'':
		return true
	}
	return false
}

func shortcodeEnd(s string, start int) int {
	for j := start + 1; j < len(s); j++ {
		c := s[j]
		if c == ':' {
			if j > start+1 {
				return j
			}
			return -1
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\x60' || c == '<' || c == '>' {
			return -1
		}
	}
	return -1
}

func isShortcodeBeforeNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == ':' || b == '/'
}

func isShortcodeAfterNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '/'
}

var lineEndingReplacer = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func normalizeLineEndings(s string) string {
	return lineEndingReplacer.Replace(s)
}
