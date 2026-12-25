// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

const (
	// emojiPanelDefaultH is the mobile emoji panel's height before the
	// keyboard has shown once and given it its own.
	emojiPanelDefaultH core.Points = 280
	// emojiPanelSearchH is the most the panel keeps above the keyboard while
	// its own search field has the keyboard up.
	emojiPanelSearchH core.Points = 220
)

// emojiPanel is the mobile composer's emoji panel, which opens below the
// input in the keyboard's place.
type emojiPanel struct {
	open *core.Signal[bool]
	// height is the panel's height, fixed when it opens.
	height *core.Signal[core.Points]
	// swap marks a panel opening as the keyboard goes down, and yield one
	// closing as the keyboard comes up for the input. Either stays folded
	// while the keyboard is up, so the composer card does not move.
	swap, yield *core.Signal[bool]
}

func newEmojiPanel(cx *core.Scope) *emojiPanel {
	return &emojiPanel{
		open:   core.NewSignal(cx, false),
		height: core.NewSignal(cx, core.Points(0)),
		swap:   core.NewSignal(cx, false),
		yield:  core.NewSignal(cx, false),
	}
}

func (ep *emojiPanel) close() {
	ep.open.Set(false)
	ep.swap.Set(false)
	ep.yield.Set(false)
}

// yieldToKeyboard lets the keyboard, coming up for the input, take the open
// panel's place.
func (ep *emojiPanel) yieldToKeyboard(cx *core.Scope) {
	if ep.open.GetUntracked() && isMobilePlatform(cx) {
		ep.yield.Set(true)
	}
}

// usesEmojiPanel reports whether the composer's emoji button opens the panel
// below the input instead of a card above it.
func (a *App) usesEmojiPanel() bool { return a.isMobileLayout() }

// closeEmojiPanels closes an open composer emoji panel, reporting whether
// one was open.
func (a *App) hasOpenEmojiPanel() bool {
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel != nil && cs.emojiPanel.open.GetUntracked() {
			return true
		}
	}
	return false
}

func (a *App) closeEmojiPanels() bool {
	closed := false
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel != nil && cs.emojiPanel.open.GetUntracked() {
			cs.emojiPanel.close()
			closed = true
		}
	}
	return closed
}

// emojiPanelHeight is the panel's height: as tall as the keyboard it takes
// the place of, measured above the bottom safe area the chat keeps clear.
func (a *App) emojiPanelHeight(cx *core.Scope) core.Points {
	h := uiPt(emojiPanelDefaultH)
	if a.keyboardHeight > 0 {
		h = a.keyboardHeight - cx.Env().SafeArea().Bottom
	}
	if win := cx.Env().Window().Height; win > 0 {
		h = min(h, win/2)
	}
	return max(h, uiPt(emojiPanelSearchH))
}

// trackKeyboardHeight remembers the software keyboard's height for the
// emoji panel to match.
func (a *App) trackKeyboardHeight(cx *core.Scope) {
	cx.Effect(func() {
		if k := cx.Env().KeyboardHeight(); k > 0 {
			a.keyboardHeight = k
		}
	})
}

// composerEmojiPanelButton toggles cs's emoji panel. On a phone it trades
// places with the keyboard and shows the keyboard's icon while the panel
// stands in its place; with no software keyboard it keeps the input's focus
// and shows itself pressed.
func (a *App) composerEmojiPanelButton(cx *core.Scope, cs *composerState, input *core.Ref) core.Node {
	ep := cs.emojiPanel
	swaps := func() bool { return isMobilePlatform(cx) }
	keyboardIcon := func() bool { return ep.open.Get() && swaps() }
	return core.View{
		LabelFunc: func() string {
			if keyboardIcon() {
				return locales.ChatShowKeyboard(cx)
			}
			return locales.ChatEmojisStickers(cx)
		},
		TestID: "composer-emoji-button",
		Role:   core.RoleButton,
		OnPress: func(core.PressEvent) {
			if ep.open.GetUntracked() {
				if !swaps() {
					ep.close()
					return
				}
				// The keyboard comes back in the panel's place.
				ep.yield.Set(true)
				input.Focus()
				return
			}
			ep.height.Set(core.Untracked(cx, func() core.Points { return a.emojiPanelHeight(cx) }))
			ep.yield.Set(false)
			ep.swap.Set(core.Untracked(cx, cx.Env().KeyboardHeight) > 0)
			ep.open.Set(true)
			if swaps() {
				cx.DismissKeyboard()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if ep.open.Get() && !swaps() {
				bg = p.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(999),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					if keyboardIcon() {
						return lucide.Keyboard()
					}
					return lucide.FaceSlightlySmiling()
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if ep.open.Get() && !swaps() {
						c = p.Text
					}
					return core.Style{FontSize: uiPt(16), Color: c}
				},
			},
		},
	}
}

// composerEmojiPanel is cs's emoji panel below the composer card. It spans
// the window's width under a hairline, like the keyboard it stands in for,
// and keeps the picker open across picks.
func (a *App) composerEmojiPanel(cx *core.Scope, cs *composerState, sideInset func() core.Points) core.Node {
	ep := cs.emojiPanel
	// The keyboard settling down ends a swap; the keyboard coming up for the
	// input closes a yielding panel.
	cx.Effect(func() {
		kb := cx.Env().KeyboardHeight()
		if !ep.open.Get() {
			return
		}
		switch {
		case kb > 0 && ep.yield.Get():
			ep.close()
		case kb == 0:
			ep.swap.Set(false)
		}
	})
	cx.Effect(func() {
		if !a.usesEmojiPanel() || cs.voiceNow().active() {
			cx.Untrack(ep.close)
		}
	})
	return core.Show{
		When: ep.open.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "composer-emoji-panel",
				StyleFunc: func() core.Style {
					p := a.roles()
					h := ep.height.Get()
					gap := uiPt(composerKeyboardGap)
					if kb := cx.Env().KeyboardHeight(); kb > 0 {
						if ep.swap.Get() || ep.yield.Get() {
							h, gap = 0, 0
						} else {
							// Its own search field raised the keyboard.
							h = min(h, uiPt(emojiPanelSearchH))
						}
					}
					inset := sideInset()
					st := core.Style{
						Direction:  core.Column,
						FlexShrink: core.NoShrink,
						Height:     core.Pt(h),
						Margin:     core.Edges{Left: -inset, Top: gap, Right: -inset},
						Background: p.View,
						Overflow:   core.Hidden,
					}
					if h > 0 {
						st.Borders = core.Edges{Top: 1}
						st.BorderColors = core.EdgeColors{Top: p.Hairline}
					}
					return st
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						a.selectedRoom.Get()
						return core.Untracked(cx, func() core.Node {
							return a.emojiPickerPanel(cx, a.composerPickerOptions(cx, cs, nil, true))
						})
					}),
				},
			}
		},
	}
}
