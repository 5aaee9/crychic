// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base/richeditor"
)

// EncodePlainText serializes a ProfilePlain document verbatim, joining
// paragraphs with "\n" and preserving every hardBreak as "\n".
func EncodePlainText(doc *richeditor.Node) string {
	if doc == nil {
		return ""
	}
	var b strings.Builder
	for i := range doc.ChildCount() {
		if i > 0 {
			b.WriteByte('\n')
		}
		writePlainNode(&b, doc.Child(i))
	}
	return b.String()
}

func writePlainNode(b *strings.Builder, n *richeditor.Node) {
	if n == nil {
		return
	}
	if n.IsText() {
		b.WriteString(n.Text)
		return
	}
	if n.Type != nil && n.Type.Name == "hardBreak" {
		b.WriteByte('\n')
		return
	}
	for i := range n.ChildCount() {
		writePlainNode(b, n.Child(i))
	}
}

// DecodePlainText builds a ProfilePlain document with one paragraph per line
// so arbitrary Markdown syntax and consecutive newlines round-trip verbatim.
func DecodePlainText(s *richeditor.Schema, text string) *richeditor.Node {
	if s == nil {
		return nil
	}
	para := s.Nodes["paragraph"]
	if para == nil {
		return nil
	}
	norm := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(norm, "\n")
	blocks := make([]*richeditor.Node, 0, len(lines))
	for _, line := range lines {
		var content *richeditor.Fragment
		if line != "" {
			content = richeditor.FragmentFrom(s.Text(line))
		}
		blocks = append(blocks, para.Create(nil, content, nil))
	}
	return s.TopNode.Create(nil, richeditor.FragmentFrom(blocks...), nil)
}

func plainExtensions(opts Options) []richeditor.Extension {
	starter := richeditor.StarterKit(richeditor.StarterOptions{
		NoTypography: true,
		NoGapCursor:  true,
	})
	allowed := map[string]bool{
		"document":  true,
		"paragraph": true,
		"text":      true,
		"hardBreak": true,
		"history":   true,
	}
	exts := make([]richeditor.Extension, 0, len(allowed)+2+len(opts.ExtraExtensions))
	for _, e := range starter {
		if allowed[e.Name] {
			exts = append(exts, e)
		}
	}
	exts = append(exts, plainMarkdownToolsExtension())
	exts = append(exts, opts.ExtraExtensions...)
	return exts
}

// plainMarkdownToolsExtension implements the same formatting commands and
// shortcuts as the rich-text profile by inserting or wrapping explicit
// Markdown syntax directly into the plain-text document.
func plainMarkdownToolsExtension() richeditor.Extension {
	wrap := func(prefix, suffix string) richeditor.Command {
		return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
			if st == nil {
				return false
			}
			if dispatch == nil {
				return true
			}
			from, to := st.Selection.From(), st.Selection.To()
			selected := ""
			if from < to {
				selected = st.Doc.TextBetween(from, to, "\n", "\n")
			}
			// Case 1: selection itself includes the prefix and suffix markers.
			if selected != "" && hasWrapper(selected, prefix, suffix) {
				unwrapped := selected[len(prefix) : len(selected)-len(suffix)]
				tr := st.Tr().InsertText(unwrapped, from, to)
				endPos := tr.Selection().To()
				startPos := max(endPos-utf16Len(unwrapped), 0)
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, startPos, endPos))
				dispatch(tr.ScrollIntoView())
				return true
			}
			// Case 2: markers sit immediately outside the selection or collapsed caret.
			preU16, sufU16 := utf16Len(prefix), utf16Len(suffix)
			if before, after := surroundingInParagraph(st, from, to, preU16, sufU16); before == prefix && after == suffix {
				tr := st.Tr()
				tr.Delete(to, to+sufU16)
				tr.Delete(from-preU16, from)
				newFrom := from - preU16
				newTo := to - preU16
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, newFrom, newTo))
				dispatch(tr.ScrollIntoView())
				return true
			}
			// Case 3: wrap selection (or insert empty pair with caret inside).
			replacement := prefix + selected + suffix
			tr := st.Tr().InsertText(replacement, from, to)
			endPos := tr.Selection().To()
			startPos := max(endPos-utf16Len(replacement), 0)
			if selected == "" {
				caretPos := min(startPos+preU16, tr.Doc.Content.Size)
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, caretPos, caretPos))
			} else {
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, startPos, endPos))
			}
			dispatch(tr.ScrollIntoView())
			return true
		}
	}

	toggleQuote := func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		if st == nil {
			return false
		}
		if dispatch == nil {
			return true
		}
		from, to := st.Selection.From(), st.Selection.To()
		rFrom := st.Doc.Resolve(from)
		rTo := st.Doc.Resolve(to)
		startIdx := rFrom.Index(0)
		endIdx := rTo.Index(0)
		if endIdx >= st.Doc.ChildCount() {
			endIdx = st.Doc.ChildCount() - 1
		}
		allQuoted := true
		for i := startIdx; i <= endIdx; i++ {
			if !strings.HasPrefix(st.Doc.Child(i).TextContent(), "> ") {
				allQuoted = false
				break
			}
		}
		tr := st.Tr()
		pos := 0
		for i := range st.Doc.ChildCount() {
			child := st.Doc.Child(i)
			if i >= startIdx && i <= endIdx {
				lineStart := tr.Mapping.Map(pos+1, 1)
				if allQuoted {
					tr.Delete(lineStart, lineStart+2)
				} else {
					tr.InsertText("> ", lineStart, lineStart)
				}
			}
			pos += child.NodeSize()
		}
		dispatch(tr.ScrollIntoView())
		return true
	}

	setLink := func(args richeditor.Attrs) richeditor.Command {
		return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
			if st == nil {
				return false
			}
			href, _ := args["href"].(string)
			href = strings.TrimSpace(href)
			if !IsSafeLinkURL(href) {
				return false
			}
			if dispatch == nil {
				return true
			}
			from, to := st.Selection.From(), st.Selection.To()
			label := href
			if from < to {
				if sel := st.Doc.TextBetween(from, to, " ", " "); sel != "" {
					label = sel
				}
			}
			md := "[" + label + "](" + href + ")"
			tr := st.Tr().InsertText(md, from, to)
			endPos := min(from+utf16Len(md), tr.Doc.Content.Size)
			tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, endPos, endPos))
			dispatch(tr.ScrollIntoView())
			return true
		}
	}

	insertMath := func(display bool) richeditor.CommandFactory {
		return func(args richeditor.Attrs) richeditor.Command {
			return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
				if st == nil {
					return false
				}
				tex, _ := args["tex"].(string)
				tex = strings.TrimSpace(tex)
				if tex == "" {
					return false
				}
				if dispatch == nil {
					return true
				}
				from, to := st.Selection.From(), st.Selection.To()
				md := "$" + tex + "$"
				if display {
					md = "$$\n" + tex + "\n$$"
				}
				tr := st.Tr().InsertText(md, from, to)
				endPos := min(from+utf16Len(md), tr.Doc.Content.Size)
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, endPos, endPos))
				dispatch(tr.ScrollIntoView())
				return true
			}
		}
	}

	clearPlain := func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		if st == nil {
			return false
		}
		from, to := st.Selection.From(), st.Selection.To()
		if from >= to {
			return false
		}
		orig := st.Doc.TextBetween(from, to, "\n", "\n")
		cleaned := stripMarkdownWrappers(orig)
		if cleaned == orig {
			return false
		}
		if dispatch == nil {
			return true
		}
		tr := st.Tr().InsertText(cleaned, from, to)
		endPos := tr.Selection().To()
		startPos := max(endPos-utf16Len(cleaned), 0)
		tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, startPos, endPos))
		dispatch(tr.ScrollIntoView())
		return true
	}

	return richeditor.Extension{
		Name: "plainMarkdownTools",
		Keys: func(*richeditor.Schema) map[string]richeditor.Command {
			return map[string]richeditor.Command{
				"Mod-b":       wrap("**", "**"),
				"Mod-i":       wrap("*", "*"),
				"Mod-Shift-x": wrap("~~", "~~"),
				"Mod-Shift-m": wrap("`", "`"),
				"Mod-Shift-p": wrap("||", "||"),
				"Mod-Shift-.": toggleQuote,
				"Mod-Shift-n": clearPlain,
			}
		},
		Commands: func(*richeditor.Schema) map[string]richeditor.CommandFactory {
			noArgs := func(cmd richeditor.Command) richeditor.CommandFactory {
				return func(richeditor.Attrs) richeditor.Command { return cmd }
			}
			return map[string]richeditor.CommandFactory{
				"toggleBold":        noArgs(wrap("**", "**")),
				"toggleItalic":      noArgs(wrap("*", "*")),
				"toggleStrike":      noArgs(wrap("~~", "~~")),
				"toggleCode":        noArgs(wrap("`", "`")),
				"toggleBlockquote":  noArgs(toggleQuote),
				CmdToggleSpoiler:    noArgs(wrap("||", "||")),
				CmdClearFormatting:  noArgs(clearPlain),
				"setLink":           setLink,
				"unsetLink":         noArgs(func(*richeditor.State, func(*richeditor.Transaction)) bool { return false }),
				CmdInsertMathInline: insertMath(false),
				CmdInsertMathBlock:  insertMath(true),
			}
		},
	}
}

func stripMarkdownWrappers(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, "> ")
	}
	out := strings.Join(lines, "\n")
	for _, pair := range [][2]string{{"**", "**"}, {"~~", "~~"}, {"||", "||"}, {"`", "`"}, {"*", "*"}} {
		for hasWrapper(out, pair[0], pair[1]) && len(out) > len(pair[0])+len(pair[1]) {
			out = out[len(pair[0]) : len(out)-len(pair[1])]
		}
	}
	if label, _, ok := parseMarkdownLink(out); ok {
		out = label
	}
	return out
}

// PlainFormatActive reports whether the explicit Markdown syntax for name
// ("bold", "italic", "strike", "code", "spoiler", "blockquote", "link") is
// active at the current selection or caret in a ProfilePlain document.
func PlainFormatActive(st *richeditor.State, name string) bool {
	if st == nil || st.Doc == nil {
		return false
	}
	switch name {
	case "bold":
		return plainWrappedActive(st, "**", "**")
	case "italic":
		return plainWrappedActive(st, "*", "*")
	case "strike":
		return plainWrappedActive(st, "~~", "~~")
	case "code":
		return plainWrappedActive(st, "`", "`")
	case MarkSpoiler:
		return plainWrappedActive(st, "||", "||")
	case "blockquote":
		from, to := st.Selection.From(), st.Selection.To()
		rFrom := st.Doc.Resolve(from)
		rTo := st.Doc.Resolve(to)
		startIdx, endIdx := rFrom.Index(0), rTo.Index(0)
		if endIdx >= st.Doc.ChildCount() {
			endIdx = st.Doc.ChildCount() - 1
		}
		if startIdx > endIdx {
			return false
		}
		for i := startIdx; i <= endIdx; i++ {
			if !strings.HasPrefix(st.Doc.Child(i).TextContent(), "> ") {
				return false
			}
		}
		return true
	case "link":
		return PlainActiveLinkHref(st) != ""
	default:
		return false
	}
}

// PlainActiveLinkHref returns the URL of a Markdown link [label](url) covering
// the selection or caret in a ProfilePlain document, or "" if none.
func PlainActiveLinkHref(st *richeditor.State) string {
	if st == nil || st.Doc == nil {
		return ""
	}
	from, to := st.Selection.From(), st.Selection.To()
	if from < to {
		if _, href, ok := parseMarkdownLink(st.Doc.TextBetween(from, to, " ", " ")); ok {
			return href
		}
	}
	r := st.Doc.Resolve(from)
	if r.Depth < 1 {
		return ""
	}
	line := r.Parent().TextContent()
	off := utf16OffsetToByte(line, r.ParentOffset)
	for i := 0; i < len(line); {
		openB := strings.IndexByte(line[i:], '[')
		if openB < 0 {
			break
		}
		openB += i
		closeB := strings.Index(line[openB+1:], "](")
		if closeB < 0 {
			break
		}
		closeB += openB + 1
		closeP := strings.IndexByte(line[closeB+2:], ')')
		if closeP < 0 {
			break
		}
		closeP += closeB + 2
		if off >= openB && off <= closeP+1 {
			href := strings.TrimSpace(line[closeB+2 : closeP])
			if IsSafeLinkURL(href) {
				return href
			}
		}
		i = closeP + 1
	}
	return ""
}

func parseMarkdownLink(s string) (label, href string, ok bool) {
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, ")") {
		return "", "", false
	}
	mid := strings.Index(s, "](")
	if mid <= 1 {
		return "", "", false
	}
	href = strings.TrimSpace(s[mid+2 : len(s)-1])
	if !IsSafeLinkURL(href) {
		return "", "", false
	}
	return s[1:mid], href, true
}

func hasWrapper(s, prefix, suffix string) bool {
	if len(s) < len(prefix)+len(suffix) || !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, suffix) {
		return false
	}
	// Distinguish single-* italic from **bold** (while still allowing ***bold+italic***).
	if prefix == "*" && suffix == "*" {
		if strings.HasPrefix(s, "**") && !strings.HasPrefix(s, "***") {
			return false
		}
	}
	return true
}

func surroundingInParagraph(st *richeditor.State, from, to, preLen, sufLen int) (string, string) {
	rFrom := st.Doc.Resolve(from)
	rTo := st.Doc.Resolve(to)
	if rFrom.Depth < 1 || rTo.Depth < 1 || rFrom.Start(1) != rTo.Start(1) {
		return "", ""
	}
	lineStart := rFrom.Start(1)
	lineEnd := rFrom.End(1)
	if from-preLen < lineStart || to+sufLen > lineEnd {
		return "", ""
	}
	return st.Doc.TextBetween(from-preLen, from, "", ""), st.Doc.TextBetween(to, to+sufLen, "", "")
}

func plainWrappedActive(st *richeditor.State, prefix, suffix string) bool {
	from, to := st.Selection.From(), st.Selection.To()
	if from < to {
		if hasWrapper(st.Doc.TextBetween(from, to, "\n", "\n"), prefix, suffix) {
			return true
		}
	}
	if before, after := surroundingInParagraph(st, from, to, utf16Len(prefix), utf16Len(suffix)); before == prefix && after == suffix {
		if prefix == "*" && suffix == "*" {
			// Avoid matching **|** as italic.
			if b2, a2 := surroundingInParagraph(st, from, to, 2, 2); b2 == "**" && a2 == "**" {
				if b3, a3 := surroundingInParagraph(st, from, to, 3, 3); b3 != "***" || a3 != "***" {
					return false
				}
			}
		}
		return true
	}
	// Collapsed caret inside an enclosing inline wrapper on the same line.
	if from == to {
		r := st.Doc.Resolve(from)
		if r.Depth < 1 {
			return false
		}
		line := r.Parent().TextContent()
		off := utf16OffsetToByte(line, r.ParentOffset)
		return offsetInsideWrapper(line, off, prefix, suffix)
	}
	return false
}

func utf16OffsetToByte(s string, off int) int {
	if off <= 0 {
		return 0
	}
	u16 := 0
	for i, r := range s {
		if u16 >= off {
			return i
		}
		if r >= 0x10000 {
			u16 += 2
		} else {
			u16++
		}
	}
	return len(s)
}

func offsetInsideWrapper(line string, off int, prefix, suffix string) bool {
	if off < 0 || off > len(line) {
		return false
	}
	in := false
	i := 0
	for i < len(line) {
		if prefix == "*" && suffix == "*" {
			if strings.HasPrefix(line[i:], "***") {
				if i < off {
					in = !in
				}
				i += 3
				continue
			}
			if strings.HasPrefix(line[i:], "**") {
				i += 2
				continue
			}
		}
		if !in && strings.HasPrefix(line[i:], prefix) {
			start := i
			i += len(prefix)
			if off > start && off <= i {
				// Caret inside the opening delimiter itself.
				return false
			}
			in = true
			continue
		}
		if in && strings.HasPrefix(line[i:], suffix) {
			end := i
			if off <= end {
				return true
			}
			i += len(suffix)
			in = false
			continue
		}
		i++
	}
	return false
}
