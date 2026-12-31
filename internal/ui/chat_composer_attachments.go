// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/theme"
)

// Outside the editor, only the main timeline accepts a window-wide media paste.
func (a *App) bindComposerPaste(cx *core.Scope, cs *composerState, focused func() bool) func(core.PasteEvent) bool {
	if cs.isMain() {
		cx.OnKey("ctrl+v", func() {
			if a.threadPageOpen() || focused() || a.selectedRoom.Get() == "" {
				return
			}
			if a.hasActiveModal() || a.selectedRoomComposerHidden() {
				return
			}
			a.pasteClipboardMediaIfPresent(cx, cs)
		})
	}
	return func(pe core.PasteEvent) bool {
		if len(pe.Files) == 0 && len(pe.URIs) == 0 {
			return false
		}
		a.handleComposerPaste(cx, cs, pe)
		return true
	}
}

func (a *App) composerAttachButton(cx *core.Scope, cs *composerState) core.Node {
	return a.attachMenu(cx, cs, core.View{
		HitSlop: rowTouchHitSlop(cx, composerButtonSize, composerButtonGap),
		Tooltip: a.tooltipFunc(func() string { return locales.ChatAttachTooltip(cx) }),
		StyleFunc: func() core.Style {
			st := composerRoundButton()
			st.Cursor = core.CursorPointer
			st.Hover = &core.Style{Background: theme.ColorHover}
			return st
		},
		Children: []core.Node{
			core.Icon{
				SVG:   lucide.Plus(),
				Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
			},
		},
	})
}

func composerDropZone(cx *core.Scope) core.Node {
	return core.View{
		TestID: "composer-drop-zone",
		Style: core.Style{
			MinHeight:      core.Pt(uiPt(144)),
			Padding:        edgesXY(uiPt(20), uiPt(24)),
			Gap:            uiPt(8),
			Background:     theme.ColorSidebar,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    theme.ColorHairline,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Icon{
				SVG:   lucide.Upload(),
				Style: core.Style{FontSize: uiPt(26), Color: theme.ColorTextSecondary},
			},
			core.Text{
				ContentFunc: func() string { return locales.ChatDropTitle(cx) },
				Style: core.Style{
					FontSize:   uiPt(15),
					FontWeight: core.FontWeightSemibold,
					Color:      theme.ColorText,
				},
			},
			core.Text{
				ContentFunc: func() string { return locales.ChatDropDesc(cx) },
				Style: core.Style{
					FontSize: uiPt(12.5),
					Color:    theme.ColorTextMuted,
				},
			},
		},
	}
}
