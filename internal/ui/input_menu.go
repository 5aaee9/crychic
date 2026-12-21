// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

type inputSelectionTracker struct {
	sig         *core.Signal[core.TextRange]
	ignoreOnce  bool
	ignoreRange core.TextRange
}

func newInputSelectionTracker(cx *core.Scope) *inputSelectionTracker {
	return &inputSelectionTracker{sig: core.NewSignal(cx, core.TextRange{})}
}

func (t *inputSelectionTracker) Get() core.TextRange {
	return t.sig.Get()
}

func (t *inputSelectionTracker) GetUntracked() core.TextRange {
	return t.sig.GetUntracked()
}

func (t *inputSelectionTracker) OnChange(r core.TextRange) {
	if t.ignoreOnce && r == t.ignoreRange {
		t.ignoreOnce = false
		return
	}
	t.ignoreOnce = false
	t.sig.Set(r)
}

func (t *inputSelectionTracker) setAfterInsert(afterInsert int, target core.TextRange) {
	if target.Start != afterInsert || target.End != afterInsert {
		t.ignoreOnce = true
		t.ignoreRange = core.TextRange{Start: afterInsert, End: afterInsert}
	} else {
		t.ignoreOnce = false
	}
	t.sig.Set(target)
}

type textInputMenuOptions struct {
	Ref      *core.Ref
	Value    func() string
	Sel      *inputSelectionTracker
	Markdown bool
	Style    core.Style
}

type markdownFormatKind uint8

const (
	mdFormatBold markdownFormatKind = iota
	mdFormatItalic
	mdFormatStrike
	mdFormatQuote
	mdFormatMonospace
	mdFormatSpoiler
	mdFormatLink
	mdFormatClear
)

// utf16Len returns the length of s in UTF-16 code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// utf16ToByteOffset converts a UTF-16 code unit offset in s into a valid UTF-8
// byte offset, clamped to [0, len(s)].
func utf16ToByteOffset(s string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	units := 0
	for i, r := range s {
		if units >= u16 {
			return i
		}
		units += utf16.RuneLen(r)
		if units > u16 {
			return i + utf8.RuneLen(r)
		}
	}
	return len(s)
}

func formatWrapMarkdown(selected, open, close string) (replacement string, selStartRel, selEndRel int) {
	if selected == "" {
		o := utf16Len(open)
		return open + close, o, o
	}
	if len(selected) >= len(open)+len(close) && strings.HasPrefix(selected, open) && strings.HasSuffix(selected, close) {
		inner := selected[len(open) : len(selected)-len(close)]
		return inner, 0, utf16Len(inner)
	}
	o := utf16Len(open)
	return open + selected + close, o, o + utf16Len(selected)
}

func formatQuoteMarkdown(selected string) (replacement string, selStartRel, selEndRel int) {
	if selected == "" {
		return "> ", 2, 2
	}
	lines := strings.Split(selected, "\n")
	allQuoted := true
	hasNonEmpty := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		hasNonEmpty = true
		if !strings.HasPrefix(line, ">") {
			allQuoted = false
			break
		}
	}
	out := make([]string, len(lines))
	if allQuoted && hasNonEmpty {
		for i, line := range lines {
			switch {
			case strings.HasPrefix(line, "> "):
				out[i] = line[2:]
			case strings.HasPrefix(line, ">"):
				out[i] = line[1:]
			default:
				out[i] = line
			}
		}
	} else {
		for i, line := range lines {
			out[i] = "> " + line
		}
	}
	res := strings.Join(out, "\n")
	return res, 0, utf16Len(res)
}

func formatMonospaceMarkdown(selected string) (replacement string, selStartRel, selEndRel int) {
	if strings.Contains(selected, "\n") {
		return formatWrapMarkdown(selected, "```\n", "\n```")
	}
	return formatWrapMarkdown(selected, "`", "`")
}

func formatLinkMarkdown(selected string) (replacement string, selStartRel, selEndRel int) {
	if selected == "" {
		return "[](url)", 1, 1
	}
	trimmed := strings.TrimSpace(selected)
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return "[text](" + trimmed + ")", 1, 5
	}
	res := "[" + selected + "](url)"
	urlStart := utf16Len("[" + selected + "](")
	return res, urlStart, urlStart + 3
}

var (
	mdClearLinkRe   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdClearQuoteRe  = regexp.MustCompile(`(?m)^>\s?`)
	mdClearFenceRe  = regexp.MustCompile("(?s)```[^\\n]*\\n?(.*?)\\n?```")
	mdClearBoldRe   = regexp.MustCompile(`\*\*(.+?)\*\*|__(.+?)__`)
	mdClearStrikeRe = regexp.MustCompile(`~~(.+?)~~`)
	mdClearSpoilRe  = regexp.MustCompile(`\|\|(.+?)\|\|`)
	mdClearCodeRe   = regexp.MustCompile("`([^`]+)`")
	mdClearItalicRe = regexp.MustCompile(`\*([^*]+)\*|_([^_]+)_`)
)

func clearMarkdownFormatting(selected string) string {
	s := selected
	s = mdClearFenceRe.ReplaceAllString(s, "$1")
	s = mdClearLinkRe.ReplaceAllString(s, "$1")
	s = mdClearQuoteRe.ReplaceAllString(s, "")
	for range 3 {
		prev := s
		s = mdClearBoldRe.ReplaceAllString(s, "$1$2")
		s = mdClearStrikeRe.ReplaceAllString(s, "$1")
		s = mdClearSpoilRe.ReplaceAllString(s, "$1")
		s = mdClearCodeRe.ReplaceAllString(s, "$1")
		s = mdClearItalicRe.ReplaceAllString(s, "$1$2")
		if s == prev {
			break
		}
	}
	return s
}

func applyMarkdownFormat(kind markdownFormatKind, text string, sel core.TextRange) (replacement string, newStart, newEnd int, ok bool) {
	start, end := sel.Start, sel.End
	if start > end {
		start, end = end, start
	}
	totalU16 := utf16Len(text)
	if start < 0 {
		start = 0
	}
	if end > totalU16 {
		end = totalU16
	}
	if start > totalU16 {
		start = totalU16
	}
	bStart := utf16ToByteOffset(text, start)
	bEnd := utf16ToByteOffset(text, end)
	selected := text[bStart:bEnd]

	var relStart, relEnd int
	switch kind {
	case mdFormatBold:
		replacement, relStart, relEnd = formatWrapMarkdown(selected, "**", "**")
	case mdFormatItalic:
		replacement, relStart, relEnd = formatWrapMarkdown(selected, "*", "*")
	case mdFormatStrike:
		replacement, relStart, relEnd = formatWrapMarkdown(selected, "~~", "~~")
	case mdFormatQuote:
		replacement, relStart, relEnd = formatQuoteMarkdown(selected)
	case mdFormatMonospace:
		replacement, relStart, relEnd = formatMonospaceMarkdown(selected)
	case mdFormatSpoiler:
		replacement, relStart, relEnd = formatWrapMarkdown(selected, "||", "||")
	case mdFormatLink:
		replacement, relStart, relEnd = formatLinkMarkdown(selected)
	case mdFormatClear:
		if selected == "" {
			return "", start, end, false
		}
		cleared := clearMarkdownFormatting(selected)
		if cleared == selected {
			return "", start, end, false
		}
		replacement, relStart, relEnd = cleared, 0, utf16Len(cleared)
	default:
		return "", start, end, false
	}
	return replacement, start + relStart, start + relEnd, true
}

func inputMenuShortcut(cx *core.Scope, shift bool, key string) string {
	if cx.Env().OS() == core.OSMacOS {
		if shift {
			return "⇧⌘" + key
		}
		return "⌘" + key
	}
	if shift {
		return "Ctrl+Shift+" + key
	}
	return "Ctrl+" + key
}

func (a *App) adwInputMenuItem(
	cx *core.Scope,
	icon func() *core.SVG,
	textFunc func() string,
	shortcut string,
	disabled func() bool,
	onSelect func(),
) core.Node {
	children := a.adwContextMenuItemChildren(icon, textFunc)
	if shortcut != "" {
		children = append(children, core.Text{
			Content:  shortcut,
			MaxLines: 1,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize:   uiPt(12),
					Color:      a.roles().TextMuted,
					FlexShrink: core.NoShrink,
					Margin:     core.Edges{Left: uiPt(12)},
				}
			},
		})
	}
	return base.MenuItem{
		LabelFunc: textFunc,
		Disabled:  disabled,
		OnSelect:  onSelect,
		StyleFunc: a.adwContextMenuItemStyle,
		Children:  children,
	}
}

// adwTextInputMenu wraps a core.Input (or a container holding one) in Crychic's
// Libadwaita context menu on desktop platforms while leaving mobile platforms
// with their native touch edit bar. When opts.Markdown is true, it also adds a
// Telegram-style Formatting submenu and binds matching keyboard shortcuts.
func (a *App) adwTextInputMenu(cx *core.Scope, opts textInputMenuOptions, trigger core.Node) core.Node {
	ref := opts.Ref
	runFormat := func(kind markdownFormatKind) {
		if ref == nil || opts.Value == nil {
			return
		}
		var sel core.TextRange
		if opts.Sel != nil {
			sel = opts.Sel.GetUntracked()
		}
		text := opts.Value()
		rep, newStart, newEnd, ok := applyMarkdownFormat(kind, text, sel)
		if !ok {
			return
		}
		start := min(sel.Start, sel.End)
		if start < 0 {
			start = 0
		}
		if total := utf16Len(text); start > total {
			start = total
		}
		ref.InsertText(rep)
		ref.SetSelection(newStart, newEnd)
		if opts.Sel != nil {
			opts.Sel.setAfterInsert(start+utf16Len(rep), core.TextRange{Start: newStart, End: newEnd})
		}
	}

	if opts.Markdown && ref != nil && opts.Value != nil {
		keyOpts := core.KeyOptions{When: core.KeyAlways, FocusWithin: ref}
		cx.OnKeyWith("mod+b", keyOpts, func() { runFormat(mdFormatBold) })
		cx.OnKeyWith("mod+i", keyOpts, func() { runFormat(mdFormatItalic) })
		cx.OnKeyWith("mod+shift+x", keyOpts, func() { runFormat(mdFormatStrike) })
		cx.OnKeyWith("mod+shift+.", keyOpts, func() { runFormat(mdFormatQuote) })
		cx.OnKeyWith("mod+shift+m", keyOpts, func() { runFormat(mdFormatMonospace) })
		cx.OnKeyWith("mod+shift+p", keyOpts, func() { runFormat(mdFormatSpoiler) })
		cx.OnKeyWith("mod+k", keyOpts, func() { runFormat(mdFormatLink) })
		cx.OnKeyWith("mod+shift+n", keyOpts, func() { runFormat(mdFormatClear) })
	}

	hasAction := func(act core.EditAction) func() bool {
		return func() bool {
			return ref == nil || ref.EditActions()&act == 0
		}
	}

	items := []core.Node{
		a.adwInputMenuItem(cx, lucide.Undo2, func() string { return locales.InputMenuUndo(cx) }, inputMenuShortcut(cx, false, "Z"), hasAction(core.EditUndo), func() { ref.Undo() }),
		a.adwInputMenuItem(cx, lucide.Redo2, func() string { return locales.InputMenuRedo(cx) }, inputMenuShortcut(cx, true, "Z"), hasAction(core.EditRedo), func() { ref.Redo() }),
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.Scissors, func() string { return locales.InputMenuCut(cx) }, inputMenuShortcut(cx, false, "X"), hasAction(core.EditCut), func() { ref.Cut() }),
		a.adwInputMenuItem(cx, lucide.Copy, func() string { return locales.InputMenuCopy(cx) }, inputMenuShortcut(cx, false, "C"), hasAction(core.EditCopy), func() { ref.Copy() }),
		a.adwInputMenuItem(cx, lucide.ClipboardPaste, func() string { return locales.InputMenuPaste(cx) }, inputMenuShortcut(cx, false, "V"), hasAction(core.EditPaste), func() { ref.Paste() }),
		a.adwInputMenuItem(cx, lucide.Trash, func() string { return locales.InputMenuDelete(cx) }, "", hasAction(core.EditCut), func() { ref.InsertText("") }),
	}

	if opts.Markdown {
		clearDisabled := func() bool {
			if opts.Sel == nil {
				return true
			}
			s := opts.Sel.Get()
			return s.Start == s.End
		}
		items = append(items,
			a.adwContextMenuSeparator(),
			a.adwContextMenuSubmenuFunc(
				cx,
				"input-formatting",
				lucide.Type,
				func() string { return locales.InputMenuFormatting(cx) },
				a.adwInputMenuItem(cx, lucide.Bold, func() string { return locales.InputMenuFormatBold(cx) }, inputMenuShortcut(cx, false, "B"), nil, func() { runFormat(mdFormatBold) }),
				a.adwInputMenuItem(cx, lucide.Italic, func() string { return locales.InputMenuFormatItalic(cx) }, inputMenuShortcut(cx, false, "I"), nil, func() { runFormat(mdFormatItalic) }),
				a.adwInputMenuItem(cx, lucide.Strikethrough, func() string { return locales.InputMenuFormatStrike(cx) }, inputMenuShortcut(cx, true, "X"), nil, func() { runFormat(mdFormatStrike) }),
				a.adwInputMenuItem(cx, lucide.Quote, func() string { return locales.InputMenuFormatQuote(cx) }, inputMenuShortcut(cx, true, "."), nil, func() { runFormat(mdFormatQuote) }),
				a.adwInputMenuItem(cx, lucide.Code, func() string { return locales.InputMenuFormatMonospace(cx) }, inputMenuShortcut(cx, true, "M"), nil, func() { runFormat(mdFormatMonospace) }),
				a.adwInputMenuItem(cx, lucide.EyeOff, func() string { return locales.InputMenuFormatSpoiler(cx) }, inputMenuShortcut(cx, true, "P"), nil, func() { runFormat(mdFormatSpoiler) }),
				a.adwContextMenuSeparator(),
				a.adwInputMenuItem(cx, lucide.Link, func() string { return locales.InputMenuFormatLink(cx) }, inputMenuShortcut(cx, false, "K"), nil, func() { runFormat(mdFormatLink) }),
				a.adwContextMenuSeparator(),
				a.adwInputMenuItem(cx, lucide.RemoveFormatting, func() string { return locales.InputMenuFormatClear(cx) }, inputMenuShortcut(cx, true, "N"), clearDisabled, func() { runFormat(mdFormatClear) }),
			),
		)
	}

	items = append(items,
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.TextCursorInput, func() string { return locales.InputMenuSelectAll(cx) }, inputMenuShortcut(cx, false, "A"), hasAction(core.EditSelectAll), func() { ref.SelectAll() }),
	)

	menu := a.adwContextMenu(opts.Style, nil, trigger, items...)
	menu.Disabled = isMobilePlatform(cx)
	return menu
}
