// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxlink"
)

func validateStringAttr(v any) error {
	if v == nil {
		return nil
	}
	if _, ok := v.(string); !ok {
		return fmt.Errorf("expected string, got %T", v)
	}
	return nil
}

func validateMentionID(v any) error {
	s, ok := v.(string)
	if !ok || s == "" {
		return fmt.Errorf("mention id must be a non-empty string")
	}
	if s == "@room" {
		return nil
	}
	if seg, ok := mxlink.BareRefAt(s); !ok || seg.User == "" || seg.Text != s {
		return fmt.Errorf("invalid Matrix user ID %q", s)
	}
	return nil
}

func validateRoomTarget(v any) error {
	s, ok := v.(string)
	if !ok || s == "" {
		return fmt.Errorf("room target must be a non-empty string")
	}
	if strings.HasPrefix(s, "#") {
		if seg, ok := mxlink.BareRefAt(s); ok && seg.Room == s {
			return nil
		}
	}
	if strings.HasPrefix(s, "!") && mxlink.RoomIDAt(s) == s {
		return nil
	}
	return fmt.Errorf("invalid Matrix room target %q", s)
}

func validateMXCAttr(v any) error {
	s, ok := v.(string)
	if !ok || !IsValidMXC(s) {
		return fmt.Errorf("invalid mxc URI %q", s)
	}
	return nil
}

var (
	// ||reason|secret||
	spoilerReasonRe = regexp.MustCompile(`(^|\s)\|\|([^|\s][^|]*?)\|([^|\s](?:[^|]*[^|\s])?)\|\|$`)
	// ||secret||
	spoilerSimpleRe = regexp.MustCompile(`(^|\s)\|\|([^|\s](?:[^|]*[^|\s])?)\|\|$`)

	// Display math block triggers: "$$ " or "$$expr$$" at the start of a block.
	mathBlockTriggerRe = regexp.MustCompile(`^\$\$\s$`)
	mathBlockClosedRe  = regexp.MustCompile(`^\$\$([^$]+)\$\$$`)

	// Inline math trigger: "$expr$" where expr has no outer whitespace and no
	// unescaped $ inside. Preceding character is checked with joinsDollar.
	mathInlineRe = regexp.MustCompile(`(^|.)\$((?:\\\$|[^$\s])(?:(?:\\\$|[^$])*(?:\\\$|[^$\s]))?)\$$`)
)

// joinsDollar matches internal/mdmath's Pandoc rule: a Latin letter, digit,
// or dollar sign next to $ indicates currency or shell variables ($5, $HOME).
func joinsDollar(r rune) bool {
	return r == '$' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func spoilerExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: MarkSpoiler,
		Marks: []richeditor.MarkSpec{{
			Name:         MarkSpoiler,
			NotInclusive: true,
			Attrs: []richeditor.AttrSpec{{
				Name:       "reason",
				Default:    "",
				HasDefault: true,
				Validate:   validateStringAttr,
			}},
		}},
		Keys: func(s *richeditor.Schema) map[string]richeditor.Command {
			return map[string]richeditor.Command{
				"Mod-Shift-p": richeditor.ToggleMark(s.Marks[MarkSpoiler], nil),
			}
		},
		Rules: func(s *richeditor.Schema) []richeditor.InputRule {
			t := s.Marks[MarkSpoiler]
			return []richeditor.InputRule{
				richeditor.MarkInputRule(spoilerReasonRe, t, func(m []string) richeditor.Attrs {
					return richeditor.Attrs{"reason": strings.TrimSpace(m[2])}
				}),
				richeditor.MarkInputRule(spoilerSimpleRe, t, nil),
			}
		},
		Commands: func(s *richeditor.Schema) map[string]richeditor.CommandFactory {
			t := s.Marks[MarkSpoiler]
			return map[string]richeditor.CommandFactory{
				CmdToggleSpoiler: func(a richeditor.Attrs) richeditor.Command { return richeditor.ToggleMark(t, a) },
				CmdSetSpoiler:    func(a richeditor.Attrs) richeditor.Command { return richeditor.SetMark(t, a) },
				CmdUnsetSpoiler:  func(richeditor.Attrs) richeditor.Command { return richeditor.UnsetMark(t) },
			}
		},
	}
}

func mathExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: "math",
		Nodes: []richeditor.NodeSpec{
			{
				Name:   NodeMathInline,
				Inline: true,
				Group:  "inline",
				Atom:   true,
				Attrs: []richeditor.AttrSpec{{
					Name:       "tex",
					Default:    "",
					HasDefault: true,
					Validate:   validateStringAttr,
				}},
				LeafText:   func(n *richeditor.Node) string { return "$" + n.AttrStr("tex") + "$" },
				RenderText: func(n *richeditor.Node) string { return "$" + n.AttrStr("tex") + "$" },
			},
			{
				Name:     NodeMathBlock,
				Group:    "block",
				Atom:     true,
				Defining: true,
				Attrs: []richeditor.AttrSpec{{
					Name:       "tex",
					Default:    "",
					HasDefault: true,
					Validate:   validateStringAttr,
				}},
				LeafText: func(n *richeditor.Node) string { return "$$\n" + n.AttrStr("tex") + "\n$$" },
			},
		},
		Rules: func(s *richeditor.Schema) []richeditor.InputRule {
			inlineType := s.Nodes[NodeMathInline]
			blockType := s.Nodes[NodeMathBlock]
			codeMark := s.Marks["code"]
			return []richeditor.InputRule{
				{
					Match: mathBlockTriggerRe,
					Handler: func(st *richeditor.State, _ []string, start, end int) *richeditor.Transaction {
						return replaceTextblockWithNode(st, blockType, richeditor.Attrs{"tex": ""}, start, end)
					},
				},
				{
					Match: mathBlockClosedRe,
					Handler: func(st *richeditor.State, match []string, start, end int) *richeditor.Transaction {
						tex := strings.TrimSpace(match[1])
						if tex == "" {
							return nil
						}
						return replaceTextblockWithNode(st, blockType, richeditor.Attrs{"tex": tex}, start, end)
					},
				},
				{
					Match: mathInlineRe,
					Handler: func(st *richeditor.State, match []string, start, end int) *richeditor.Transaction {
						lead := match[1]
						if lead != "" {
							r := []rune(lead)[0]
							if joinsDollar(r) {
								return nil
							}
						}
						tex := strings.TrimSpace(match[2])
						if tex == "" {
							return nil
						}
						from := start + utf16Len(lead)
						if codeMark != nil && from < end && st.Doc.RangeHasMark(from, end, codeMark) {
							return nil
						}
						node := inlineType.Create(richeditor.Attrs{"tex": tex}, nil, nil)
						tr := st.Tr().ReplaceWith(from, end, node)
						pos := from + node.NodeSize()
						tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, pos, pos))
						return tr.ScrollIntoView()
					},
				},
			}
		},
		Commands: func(s *richeditor.Schema) map[string]richeditor.CommandFactory {
			inlineType := s.Nodes[NodeMathInline]
			blockType := s.Nodes[NodeMathBlock]
			return map[string]richeditor.CommandFactory{
				CmdInsertMathInline: func(a richeditor.Attrs) richeditor.Command {
					return insertMathInlineCmd(inlineType, a)
				},
				CmdSetMathInline: func(a richeditor.Attrs) richeditor.Command {
					return setSelectedNodeAttrCmd(inlineType, "tex", a)
				},
				CmdInsertMathBlock: func(a richeditor.Attrs) richeditor.Command {
					return insertMathBlockCmd(blockType, a)
				},
				CmdSetMathBlock: func(a richeditor.Attrs) richeditor.Command {
					return setSelectedNodeAttrCmd(blockType, "tex", a)
				},
			}
		},
	}
}

func replaceTextblockWithNode(st *richeditor.State, typ *richeditor.NodeType, attrs richeditor.Attrs, start, end int) *richeditor.Transaction {
	r := st.Doc.Resolve(start)
	if r.Depth == 0 {
		return nil
	}
	// Do not replace a details summary line with a block node.
	if r.Parent().Type.Name == "detailsSummary" {
		return nil
	}
	node := typ.Create(attrs, nil, nil)
	if node == nil {
		return nil
	}
	tr := st.Tr()
	if r.ParentOffset == 0 && end == r.End(r.Depth) {
		before := r.Before(r.Depth)
		tr.ReplaceRangeWith(before, r.After(r.Depth), node)
		if tr.Err == nil && before < tr.Doc.Content.Size {
			tr.SetSelection(richeditor.NodeSelectionAt(tr.Doc, before))
		}
	} else {
		tr.ReplaceRangeWith(start, end, node)
	}
	return tr.ScrollIntoView()
}

func insertMathInlineCmd(typ *richeditor.NodeType, a richeditor.Attrs) richeditor.Command {
	return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		tex, _ := a["tex"].(string)
		if tex == "" && !st.Selection.Empty() {
			tex = strings.TrimSpace(st.Doc.TextBetween(st.Selection.From(), st.Selection.To(), " ", ""))
		}
		node := typ.Create(richeditor.Attrs{"tex": tex}, nil, nil)
		if node == nil {
			return false
		}
		if dispatch != nil {
			from := st.Selection.From()
			tr := st.Tr().ReplaceSelectionWith(node, false)
			pos := min(from+node.NodeSize(), tr.Doc.Content.Size)
			tr.SetSelection(richeditor.SelectionNear(tr.Doc.Resolve(pos), 1))
			dispatch(tr.ScrollIntoView())
		}
		return true
	}
}

func insertMathBlockCmd(typ *richeditor.NodeType, a richeditor.Attrs) richeditor.Command {
	return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		tex, _ := a["tex"].(string)
		if tex == "" && !st.Selection.Empty() {
			tex = strings.TrimSpace(st.Doc.TextBetween(st.Selection.From(), st.Selection.To(), "\n", ""))
		}
		node := typ.Create(richeditor.Attrs{"tex": tex}, nil, nil)
		if node == nil {
			return false
		}
		if dispatch != nil {
			tr := st.Tr().ReplaceSelectionWith(node, false)
			dispatch(tr.ScrollIntoView())
		}
		return true
	}
}

func setSelectedNodeAttrCmd(typ *richeditor.NodeType, attr string, a richeditor.Attrs) richeditor.Command {
	return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		sel, ok := st.Selection.(*richeditor.NodeSelection)
		if !ok || sel.Node == nil || sel.Node.Type != typ {
			return false
		}
		val, exists := a[attr]
		if !exists {
			return false
		}
		if dispatch != nil {
			tr := st.Tr().SetNodeAttribute(sel.From(), attr, val)
			dispatch(tr.ScrollIntoView())
		}
		return true
	}
}

func mentionExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: "matrixMentions",
		Nodes: []richeditor.NodeSpec{
			{
				Name:   NodeMention,
				Inline: true,
				Group:  "inline",
				Atom:   true,
				Attrs: []richeditor.AttrSpec{
					{Name: "id", Validate: validateMentionID},
					{Name: "label", Default: "", HasDefault: true, Validate: validateStringAttr},
				},
				LeafText: func(n *richeditor.Node) string { return n.AttrStr("id") },
				RenderText: func(n *richeditor.Node) string {
					idStr := n.AttrStr("id")
					if idStr == "@room" {
						return "@room"
					}
					if label := strings.TrimSpace(n.AttrStr("label")); label != "" {
						if strings.HasPrefix(label, "@") {
							return label
						}
						return "@" + label
					}
					return idStr
				},
			},
			{
				Name:   NodeRoomMention,
				Inline: true,
				Group:  "inline",
				Atom:   true,
				Attrs: []richeditor.AttrSpec{
					{Name: "target", Validate: validateRoomTarget},
					{Name: "label", Default: "", HasDefault: true, Validate: validateStringAttr},
					{Name: "eventId", Default: "", HasDefault: true, Validate: validateStringAttr},
					{Name: "via", Default: "", HasDefault: true, Validate: validateStringAttr},
				},
				LeafText: func(n *richeditor.Node) string { return roomMentionFallback(n) },
				RenderText: func(n *richeditor.Node) string {
					return cmp.Or(strings.TrimSpace(n.AttrStr("label")), n.AttrStr("target"))
				},
			},
		},
		Commands: func(s *richeditor.Schema) map[string]richeditor.CommandFactory {
			mentionType := s.Nodes[NodeMention]
			roomType := s.Nodes[NodeRoomMention]
			return map[string]richeditor.CommandFactory{
				CmdInsertMention: func(a richeditor.Attrs) richeditor.Command {
					return insertInlineAtomCmd(mentionType, a, true)
				},
				CmdInsertRoomMention: func(a richeditor.Attrs) richeditor.Command {
					return insertInlineAtomCmd(roomType, a, true)
				},
			}
		},
	}
}

func customEmoteExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: NodeCustomEmote,
		Nodes: []richeditor.NodeSpec{{
			Name:   NodeCustomEmote,
			Inline: true,
			Group:  "inline",
			Atom:   true,
			Attrs: []richeditor.AttrSpec{
				{Name: "src", Validate: validateMXCAttr},
				{Name: "shortcode", Default: "", HasDefault: true, Validate: validateStringAttr},
				{Name: "alt", Default: "", HasDefault: true, Validate: validateStringAttr},
			},
			LeafText:   emoteShortcodeToken,
			RenderText: emoteShortcodeToken,
		}},
		Commands: func(s *richeditor.Schema) map[string]richeditor.CommandFactory {
			emoteType := s.Nodes[NodeCustomEmote]
			return map[string]richeditor.CommandFactory{
				CmdInsertCustomEmote: func(a richeditor.Attrs) richeditor.Command {
					return insertInlineAtomCmd(emoteType, a, false)
				},
			}
		},
	}
}

func emoteShortcodeToken(n *richeditor.Node) string {
	sc := strings.Trim(strings.TrimSpace(n.AttrStr("shortcode")), ":")
	if sc != "" {
		return ":" + sc + ":"
	}
	alt := strings.TrimSpace(n.AttrStr("alt"))
	if alt != "" {
		return alt
	}
	return ":emoji:"
}

func roomMentionFallback(n *richeditor.Node) string {
	if n.AttrStr("eventId") != "" {
		if href := roomMentionURL(n); href != "" {
			return href
		}
	}
	return n.AttrStr("target")
}

func roomMentionURL(n *richeditor.Node) string {
	target := strings.TrimSpace(n.AttrStr("target"))
	if len(target) < 2 {
		return ""
	}
	uri := id.MatrixURI{
		Sigil1: rune(target[0]),
		MXID1:  target[1:],
	}
	if ev := strings.TrimSpace(n.AttrStr("eventId")); ev != "" {
		uri.Sigil2 = '$'
		uri.MXID2 = strings.TrimPrefix(ev, "$")
	}
	if viaRaw := strings.TrimSpace(n.AttrStr("via")); viaRaw != "" {
		for part := range strings.SplitSeq(viaRaw, ",") {
			if s := strings.TrimSpace(part); s != "" {
				uri.Via = append(uri.Via, s)
			}
		}
	}
	return uri.MatrixToURL()
}

func insertInlineAtomCmd(typ *richeditor.NodeType, a richeditor.Attrs, trailingSpace bool) richeditor.Command {
	return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
		// Validate required attributes before typ.Create (which panics on missing required attrs).
		for _, spec := range typ.Spec.Attrs {
			v, exists := a[spec.Name]
			if !exists {
				if !spec.HasDefault {
					return false
				}
				v = spec.Default
			}
			if spec.Validate != nil {
				if err := spec.Validate(v); err != nil {
					return false
				}
			}
		}
		node := typ.Create(a, nil, nil)
		if node == nil || node.Check() != nil {
			return false
		}
		if dispatch != nil {
			from, to := st.Selection.From(), st.Selection.To()
			var tr *richeditor.Transaction
			if trailingSpace {
				if after := st.Doc.Resolve(to).NodeAfter(); after != nil && after.IsText() && strings.HasPrefix(after.Text, " ") {
					to++
				}
				tr = st.Tr().ReplaceWith(from, to, node, st.Schema.Text(" "))
				end := min(from+node.NodeSize()+1, tr.Doc.Content.Size)
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, end, end))
			} else {
				tr = st.Tr().ReplaceWith(from, to, node)
				end := min(from+node.NodeSize(), tr.Doc.Content.Size)
				tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, end, end))
			}
			dispatch(tr.ScrollIntoView())
		}
		return true
	}
}

// ClearFormatting removes all inline marks in the selection and resets
// headings to paragraphs.
func ClearFormatting(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
	tr := st.Tr()
	changed := false
	defaultBlock := st.Schema.DefaultBlock()
	if st.Selection.Empty() {
		if len(st.StoredMarks) > 0 || (st.StoredMarks == nil && len(st.Selection.FromPos().MarksHere()) > 0) {
			tr.SetStoredMarks([]*richeditor.Mark{})
			changed = true
		}
	}
	for _, r := range st.Selection.Ranges() {
		from, to := r.From.Pos, r.To.Pos
		if from < to {
			for _, mt := range st.Schema.Marks {
				if st.Doc.RangeHasMark(from, to, mt) {
					tr.RemoveMark(from, to, nil, mt)
					changed = true
				}
			}
		}
		if defaultBlock != nil {
			var needsReset bool
			st.Doc.NodesBetween(from, to, func(n *richeditor.Node, _ int, _ *richeditor.Node, _ int) bool {
				if n.IsTextblock() && n.Type != defaultBlock && n.Type.Name == "heading" {
					needsReset = true
					return false
				}
				return true
			}, 0)
			if needsReset {
				tr.SetBlockType(from, to, defaultBlock, nil)
				changed = true
			}
		}
	}
	if !changed {
		return false
	}
	if dispatch != nil {
		tr.SetStoredMarks([]*richeditor.Mark{})
		dispatch(tr.ScrollIntoView())
	}
	return true
}

func clearFormattingExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: "clearFormatting",
		Keys: func(*richeditor.Schema) map[string]richeditor.Command {
			return map[string]richeditor.Command{
				"Mod-Shift-n": ClearFormatting,
			}
		},
		Commands: func(*richeditor.Schema) map[string]richeditor.CommandFactory {
			return map[string]richeditor.CommandFactory{
				CmdClearFormatting: func(richeditor.Attrs) richeditor.Command { return ClearFormatting },
			}
		},
	}
}

func clipboardExtension() richeditor.Extension {
	return richeditor.Extension{
		Name: "matrixClipboard",
		Plugins: func(s *richeditor.Schema) []*richeditor.Plugin {
			return []*richeditor.Plugin{{
				Key: "matrixClipboard",
				ClipboardTextSerializer: func(slice *richeditor.Slice) string {
					if slice == nil || slice.Content.ChildCount() == 0 {
						return ""
					}
					wrapper := &richeditor.Node{Type: s.TopNode, Content: slice.Content}
					return strings.TrimSuffix(EncodeMarkdown(wrapper), "\n")
				},
			}}
		},
	}
}

// guardSlashCommandInputRules wraps all extension input rules so that typing
// a slash command ("/cmd ...") does not trigger Markdown or math input rules.
func guardSlashCommandInputRules(exts []richeditor.Extension) []richeditor.Extension {
	out := make([]richeditor.Extension, len(exts))
	for i, ext := range exts {
		if ext.Rules != nil {
			orig := ext.Rules
			ext.Rules = func(s *richeditor.Schema) []richeditor.InputRule {
				rules := orig(s)
				guarded := make([]richeditor.InputRule, len(rules))
				for j, rule := range rules {
					r := rule
					origHandler := r.Handler
					r.Handler = func(st *richeditor.State, match []string, start, end int) *richeditor.Transaction {
						if IsSlashCommandDoc(st.Doc) {
							return nil
						}
						return origHandler(st, match, start, end)
					}
					guarded[j] = r
				}
				return guarded
			}
		}
		out[i] = ext
	}
	return out
}
