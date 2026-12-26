// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

type textInputMenuOptions struct {
	Ref   *core.Ref
	Style core.Style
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

// adwTextInputMenu wraps a plain-text core.Input (or a container holding one)
// in Crychic's Libadwaita context menu on desktop platforms while leaving
// mobile platforms with their native touch edit bar.
func (a *App) adwTextInputMenu(cx *core.Scope, opts textInputMenuOptions, trigger core.Node) core.Node {
	ref := opts.Ref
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
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.TextCursorInput, func() string { return locales.InputMenuSelectAll(cx) }, inputMenuShortcut(cx, false, "A"), hasAction(core.EditSelectAll), func() { ref.SelectAll() }),
	}

	menu := a.adwContextMenu(opts.Style, nil, trigger, items...)
	menu.Disabled = isMobilePlatform(cx)
	return menu
}
