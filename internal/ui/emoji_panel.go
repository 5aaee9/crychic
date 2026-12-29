// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"time"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/theme"

	"github.com/nsgo-dev/nsgo/base"
	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

const (
	keyboardSettleDelay = 150 * time.Millisecond

	emojiPanelGrabberHitH core.Points = 16
	emojiPanelGrabberW    core.Points = 32
	emojiPanelGrabberH    core.Points = 3.5
)

// emojiPanelDetents are the heights the panel rests at.
type emojiPanelDetents struct {
	peek, full core.Points
}

// emojiPanel is the mobile composer's emoji panel below the input. A
// base.DockedSheet moves it; this is what the composer decides about it.
type emojiPanel struct {
	open       *core.Signal[bool]
	expanded   *core.Signal[bool]
	searchOpen *core.Signal[bool]
	// swap is set while a panel opened over the keyboard waits for it to leave.
	swap *core.Signal[bool]
	// searchKeyboard is set from the panel's search raising the keyboard until
	// the keyboard is gone, which is after the search closes.
	searchKeyboard *core.Signal[bool]
	// yields is set from opening until a dismissal. It outlasts open when the
	// keyboard takes the panel's place, so the composer waits for the keyboard
	// to reach its full height.
	yields  *core.Signal[bool]
	detents *core.Signal[emojiPanelDetents]
	// column is the timeline and composer column the panel expands over.
	column *core.Ref
	body   core.Ref
}

func newEmojiPanel(cx *core.Scope) *emojiPanel {
	return &emojiPanel{
		open:           core.NewSignal(cx, false),
		expanded:       core.NewSignal(cx, false),
		searchOpen:     core.NewSignal(cx, false),
		swap:           core.NewSignal(cx, false),
		searchKeyboard: core.NewSignal(cx, false),
		yields:         core.NewSignal(cx, false),
		detents:        core.NewSignal(cx, emojiPanelDetents{}),
	}
}

func (ep *emojiPanel) close() {
	ep.open.Set(false)
	ep.searchOpen.Set(false)
	ep.swap.Set(false)
	ep.searchKeyboard.Set(false)
	ep.yields.Set(false)
}

// setExpanded moves the bottom bar with DockedSheet's own detent spring, so it
// stays at the window's bottom while the panel moves.
func (ep *emojiPanel) setExpanded(cx *core.Scope, expanded bool) {
	if ep.expanded.GetUntracked() == expanded {
		return
	}
	if !core.Untracked(cx, cx.Env().ReduceMotion) {
		ep.body.AnimateLayout(core.LayoutAnimation{Update: &core.LayoutTransition{
			Curve:        core.LayoutSpring,
			Response:     320 * time.Millisecond,
			DampingRatio: 0.9,
		}})
	}
	ep.expanded.Set(expanded)
}

// yieldToKeyboard gives the panel's place to the keyboard the composer raises.
func (ep *emojiPanel) yieldToKeyboard(cx *core.Scope) {
	if !ep.open.GetUntracked() || !isMobilePlatform(cx) {
		return
	}
	ep.setExpanded(cx, false)
	ep.searchOpen.Set(false)
	ep.searchKeyboard.Set(false)
	ep.swap.Set(false)
}

// searching reports, tracked, whether the panel stands above the keyboard its
// own search raised.
func (ep *emojiPanel) searching(cx *core.Scope) bool {
	return ep.open.Get() && cx.Env().KeyboardHeight() > 0 && (ep.searchOpen.Get() || ep.searchKeyboard.Get())
}

func (ep *emojiPanel) keyboardPolicy(cx *core.Scope) base.KeyboardPolicy {
	switch {
	case !isMobilePlatform(cx) || ep.searching(cx):
		return base.KeyboardAvoid
	case ep.swap.Get():
		return base.KeyboardReplace
	case ep.yields.Get():
		return base.KeyboardYield
	default:
		return base.KeyboardAvoid
	}
}

// followKeyboard ends a swap or a search once the keyboard is gone, and closes
// the panel when the composer's keyboard comes up.
func (ep *emojiPanel) followKeyboard(cx *core.Scope) {
	cx.Effect(func() {
		keyboard := cx.Env().KeyboardHeight()
		open, swap := ep.open.Get(), ep.swap.Get()
		search, searchKeyboard := ep.searchOpen.Get(), ep.searchKeyboard.Get()
		switch {
		case keyboard <= 0:
			ep.swap.Set(false)
			ep.searchKeyboard.Set(false)
		case !open || swap:
		case search:
			ep.searchKeyboard.Set(true)
		case !searchKeyboard:
			ep.open.Set(false)
		}
	})
}

func (a *App) usesEmojiPanel() bool { return a.isMobileLayout() }

func (a *App) hasOpenEmojiPanel() bool {
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel.open.GetUntracked() {
			return true
		}
	}
	return false
}

func (a *App) closeEmojiPanels(_ *core.Scope) bool {
	closed := false
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel.open.GetUntracked() {
			cs.emojiPanel.close()
			closed = true
		}
	}
	return closed
}

func isLandscapeWindow(win core.Size) bool {
	return win.Width > 0 && win.Height > 0 && win.Width > win.Height
}

func (a *App) storedKeyboardHeight(win core.Size) core.Points {
	if isLandscapeWindow(win) {
		return a.keyboardHeightLandscape
	}
	return a.keyboardHeightPortrait
}

func (a *App) setStoredKeyboardHeight(win core.Size, h core.Points, persist bool) {
	rounded := int(math.Round(float64(h)))
	if rounded <= 0 {
		return
	}
	landscape := isLandscapeWindow(win)
	if landscape {
		a.keyboardHeightLandscape = h
	} else {
		a.keyboardHeightPortrait = h
	}
	if !persist || a.prefsStore == nil {
		return
	}
	cur := a.prefsStore.Get()
	if landscape {
		if cur.KeyboardHeightLandscape == rounded {
			return
		}
		a.prefsStore.Save(func(p *config.Preferences) { p.KeyboardHeightLandscape = rounded })
		return
	}
	if cur.KeyboardHeightPortrait == rounded {
		return
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.KeyboardHeightPortrait = rounded })
}

// chatBottomMetrics reads, tracked, what the emoji panel's heights depend on.
// The column's height is 0 until it has been laid out.
func (a *App) chatBottomMetrics(cx *core.Scope, ep *emojiPanel) chatBottomMetrics {
	env := cx.Env()
	win, safe := env.Window(), env.SafeArea()
	m := chatBottomMetrics{
		windowHeight:       win.Height,
		safeTop:            safe.Top,
		safeBottom:         safe.Bottom,
		keyboardHeight:     env.KeyboardHeight(),
		lastKeyboardHeight: a.storedKeyboardHeight(win),
	}
	if f, ok := ep.column.Frame(); ok {
		m.columnHeight = f.Size.Height
	}
	return m
}

func (a *App) emojiPanelDetents(cx *core.Scope, ep *emojiPanel) emojiPanelDetents {
	return core.Untracked(cx, func() emojiPanelDetents {
		m := a.chatBottomMetrics(cx, ep)
		return emojiPanelDetents{peek: m.panelPeekHeight(), full: m.panelFullHeight()}
	})
}

// emojiPanelSearchHeight is the panel's height while ep.searching.
func (a *App) emojiPanelSearchHeight(cx *core.Scope, ep *emojiPanel) core.Points {
	return min(a.chatBottomMetrics(cx, ep).panelSearchHeight(ep.expanded.Get()), ep.detents.Get().peek)
}

func (a *App) openEmojiPanel(cx *core.Scope, ep *emojiPanel) {
	show := func() {
		ep.expanded.Set(false)
		ep.searchOpen.Set(false)
		ep.searchKeyboard.Set(false)
		ep.swap.Set(core.Untracked(cx, cx.Env().KeyboardHeight) > 0)
		ep.yields.Set(true)
		ep.open.Set(true)
		if isMobilePlatform(cx) {
			cx.DismissKeyboard()
		}
	}
	detents := a.emojiPanelDetents(cx, ep)
	if detents == ep.detents.GetUntracked() {
		show()
		return
	}
	// DockedSheet fixes its detents when built and does not animate the
	// composer before its first layout, so a rebuilt dock opens after it.
	ep.detents.Set(detents)
	cx.Post(show)
}

// trackKeyboardHeight remembers the settled software keyboard height per
// orientation, ignoring shrinking IME close-animation frames.
func (a *App) trackKeyboardHeight(cx *core.Scope) {
	if a.prefsStore != nil {
		p := a.prefsStore.Get()
		if p.KeyboardHeightPortrait > 0 {
			a.keyboardHeightPortrait = core.Points(p.KeyboardHeightPortrait)
		}
		if p.KeyboardHeightLandscape > 0 {
			a.keyboardHeightLandscape = core.Points(p.KeyboardHeightLandscape)
		}
	}
	var peak core.Points
	settle := newScopeTimer(cx)
	cx.Effect(func() {
		k := cx.Env().KeyboardHeight()
		win := cx.Env().Window()
		settle.Cancel()
		if k <= 0 {
			peak = 0
			return
		}
		if k < uiPt(emojiPanelSearchH) || k < peak {
			return
		}
		peak = k
		if cur := a.storedKeyboardHeight(win); cur == 0 || k > cur {
			a.setStoredKeyboardHeight(win, k, false)
		}
		settle.After(keyboardSettleDelay, func() { a.setStoredKeyboardHeight(win, k, true) })
	})
}

func (a *App) composerEmojiPanelButton(cx *core.Scope, cs *composerState) core.Node {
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
		TestID:  "composer-emoji-button",
		Role:    core.RoleButton,
		HitSlop: rowTouchHitSlop(cx, composerButtonSize, 4),
		OnPress: func(core.PressEvent) {
			switch {
			case !ep.open.GetUntracked():
				a.openEmojiPanel(cx, ep)
			case swaps():
				ep.yieldToKeyboard(cx)
				cs.focusEditor()
			default:
				ep.close()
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

// composerDock puts composer above its emoji panel at the end of column, and
// both above the keyboard.
func (a *App) composerDock(cx *core.Scope, cs *composerState, column *core.Ref, composer core.Node) core.Node {
	ep := cs.emojiPanel
	ep.column = column
	ep.detents.Set(a.emojiPanelDetents(cx, ep))
	ep.followKeyboard(cx)
	cx.Effect(func() {
		if !a.usesEmojiPanel() || cs.voiceNow().active() {
			cx.Untrack(ep.close)
		}
	})
	a.registerBackHandler(cx, backPriorityDrawer, backHandler{
		higherPriority: true,
		canHandle:      ep.open.GetUntracked,
		handle: func() bool {
			if !ep.open.GetUntracked() {
				return false
			}
			ep.close()
			return true
		},
	})
	// New detents build the dock again; the composer moves along with its state.
	held := core.NewHolder(cx, func(*core.Scope) core.Node { return composer })
	windowHeight := func() core.Points { return cx.Env().Window().Height }
	return core.View{
		PointerEvents:  core.PointerEventsBoxNone,
		LayoutResetKey: func() any { return a.composerTargetOf(cs) },
		// DockedSheet clips the panel to its parent, and this one is only as
		// tall as the composer. The runway above it, taken back by the margin,
		// gives the expanded panel room over the timeline.
		StyleFunc: func() core.Style {
			margin := core.Edges{Top: -windowHeight()}
			if ep.searching(cx) {
				// The dock reserves its peek. The search strip is lower.
				margin.Bottom = a.emojiPanelSearchHeight(cx, ep) - ep.detents.Get().peek
			}
			return core.Style{Direction: core.Column, FlexShrink: core.NoShrink, Margin: margin}
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					return core.Style{Height: core.Pt(windowHeight()), FlexShrink: core.NoShrink}
				},
			},
			core.Dynamic(func(dockCx *core.Scope) core.Node {
				return a.composerEmojiPanel(dockCx, cs, ep.detents.Get(), held.Place())
			}),
		},
	}
}

func (a *App) composerEmojiPanel(cx *core.Scope, cs *composerState, detents emojiPanelDetents, composer core.Node) core.Node {
	ep := cs.emojiPanel
	peek, full := base.DetentHeight(detents.peek), base.DetentHeight(detents.full)
	return base.DockedSheet{
		TestID: "composer-emoji-panel",
		Open:   ep.open.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && !core.Untracked(cx, func() bool { return ep.searching(cx) }) {
				ep.close()
			}
		},
		CloseOnSwipe:       true,
		Mode:               base.DockedSheetReservePeek,
		KeyboardPolicyFunc: func() base.KeyboardPolicy { return ep.keyboardPolicy(cx) },
		Detents:            []base.SheetDetent{peek, full},
		Detent: func() base.SheetDetent {
			if ep.expanded.Get() {
				return full
			}
			return peek
		},
		OnDetentChange: func(next base.SheetDetent) {
			if core.Untracked(cx, cx.Env().KeyboardHeight) <= 0 {
				ep.setExpanded(cx, next == full)
			}
		},
		Companion: []core.Node{composer},

		Grabber:          true,
		GrabberLabelFunc: func() string { return baselocales.SheetGrabber(cx) },
		GrabberStyle: core.Style{
			Height:     core.Pt(uiPt(emojiPanelGrabberHitH)),
			FlexShrink: core.NoShrink,
			Cursor:     core.CursorPointer,
		},
		GrabberStyleFunc: func() core.Style {
			if cx.Env().KeyboardHeight() > 0 {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		},
		GrabberContent: []core.Node{core.View{
			TestID: "composer-emoji-panel-grabber",
			Style: core.Style{
				Height:         core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{core.View{Style: core.Style{
				Width:        core.Pt(uiPt(emojiPanelGrabberW)),
				Height:       core.Pt(uiPt(emojiPanelGrabberH)),
				CornerRadius: uiPt(999),
				Background:   theme.ColorFillStronger,
			}}},
		}},

		Style: core.Style{Direction: core.Column, Background: theme.ColorView, Overflow: core.Hidden},
		StyleFunc: func() core.Style {
			if !ep.searching(cx) {
				return core.Style{}
			}
			h := a.emojiPanelSearchHeight(cx, ep)
			return core.Style{Height: core.Pt(h), Bottom: core.Pt(detents.peek - h)}
		},
		Children: []core.Node{core.View{
			Ref:    &ep.body,
			TestID: "composer-emoji-panel-body",
			// The panel is always laid out at its full height. The body takes
			// only the part in view, which keeps the bottom bar on screen.
			StyleFunc: func() core.Style {
				var h core.Points
				switch {
				case ep.searching(cx):
					h = a.emojiPanelSearchHeight(cx, ep)
				case ep.expanded.Get():
					h = detents.full - uiPt(emojiPanelGrabberHitH)
				default:
					h = detents.peek - uiPt(emojiPanelGrabberHitH)
				}
				return core.Style{Direction: core.Column, FlexShrink: core.NoShrink, Height: core.Pt(h)}
			},
			Children: []core.Node{core.Dynamic(func(pickerCx *core.Scope) core.Node {
				a.selectedRoom.Get()
				return core.Untracked(pickerCx, func() core.Node {
					opts := a.composerPickerOptions(pickerCx, cs, nil, true)
					opts.OnDemandSearch = true
					opts.SearchOpen = ep.searchOpen
					opts.BottomBarSafeInset = func() core.Points {
						if !isMobilePlatform(cx) || ep.searching(cx) {
							return 0
						}
						return cx.Env().SafeArea().Bottom
					}
					return a.emojiPickerPanel(pickerCx, opts)
				})
			})},
		}},
	}
}
