// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	dockedSheetDismissRatio    = 0.30
	dockedSheetDismissVelocity = 800
	dockedSheetDetentVelocity  = 500
	dockedSheetExpandThreshold = 80
)

func dockedSheetSpring() core.LayoutAnimation {
	tr := motionLayoutSpring(320 * time.Millisecond)
	return core.LayoutAnimation{Update: &tr}
}

// dockedSheet is a bottom-docked panel that pushes its companion/siblings upward
// in flow (using upstream Ref.AnimateLayout sibling propagation) and optionally
// expands to a taller detent over the content above without resizing that
// content.
type dockedSheet struct {
	TakesBack func() bool
	TestID    string
	Open      func() bool
	OnClose   func()

	PeekHeight func() core.Points
	FullHeight func() core.Points
	Expanded   func() bool
	OnExpand   func(bool)

	// Companion sits directly above the panel inside the dock (e.g. composer).
	// When nil, only the panel is rendered and pushes preceding siblings upward.
	Companion core.Node

	// ReplaceKeyboard coordinates with EnvKeyboard and reserveKeyboardFloor so
	// swapping between the software keyboard and the panel keeps Companion fixed.
	ReplaceKeyboard bool
	// ParentSafeBottom is true when an ancestor already applies EnvSafeArea
	// bottom padding that the panel should cover flush to the screen bottom.
	ParentSafeBottom bool
	Searching        func() bool
	SearchHeight     func() core.Points
	Yielding         func() bool

	CloseOnSwipe bool
	// CloseHold retains the panel's content (inert, at height 0) for this
	// duration while closing so the pushed sibling slides down over visible
	// content rather than an empty void.
	CloseHold time.Duration

	Grabber          bool
	GrabberLabelFunc func() string
	GrabberStyle     core.Style
	GrabberStyleFunc func() core.Style
	GrabberContent   []core.Node

	Style     core.Style
	StyleFunc func() core.Style
	Children  []core.Node
}

func (s dockedSheet) Render(cx *core.Scope) core.Node {
	var dockRef core.Ref
	dragDelta := core.NewSignal[core.Points](cx, 0)
	dragging := core.NewSignal(cx, false)
	var dragStartH core.Points

	isOpen := func() bool { return s.Open != nil && s.Open() }
	isYielding := func() bool { return s.Yielding != nil && s.Yielding() }
	isShown := func() bool { return isOpen() || isYielding() }
	isExpanded := func() bool { return s.FullHeight != nil && s.Expanded != nil && s.Expanded() }
	isSearching := func() bool { return s.Searching != nil && s.Searching() }

	peekH := func() core.Points {
		if s.PeekHeight == nil {
			return 0
		}
		return max(s.PeekHeight(), 0)
	}
	fullH := func() core.Points {
		p := peekH()
		if s.FullHeight == nil {
			return p
		}
		return max(s.FullHeight(), p)
	}
	restH := func() core.Points {
		if isSearching() && s.SearchHeight != nil {
			return max(s.SearchHeight(), 0)
		}
		if isExpanded() {
			return fullH()
		}
		return peekH()
	}

	// Keep the keyboard floor reserved while the panel replaces or yields to
	// the software keyboard, releasing it cleanly when closed or searching.
	if s.ReplaceKeyboard {
		floor := reserveKeyboardFloor(cx, 0)
		cx.Effect(func() {
			var want core.Points
			if isShown() && !isSearching() {
				want = peekH()
			}
			floor.Set(want)
		})
	}

	animate := func() {
		if core.Untracked(cx, cx.Env().ReduceMotion) {
			return
		}
		if s.CloseHold > 0 {
			dockRef.AnimateLayout(core.LayoutAnimation{
				Update: &core.LayoutTransition{
					Curve:    core.LayoutEaseOut,
					Duration: s.CloseHold,
				},
			})
			return
		}
		dockRef.AnimateLayout(dockedSheetSpring())
	}

	// Animate open/close and detent switches unless swapping directly with the
	// keyboard (where the composer must stay put with zero LayoutAnimation).
	prevShown := core.Untracked(cx, isShown)
	prevExpanded := core.Untracked(cx, isExpanded)
	cx.Effect(func() {
		shown := isShown()
		exp := isExpanded()
		cx.Untrack(func() {
			shownChanged := shown != prevShown
			expChanged := exp != prevExpanded
			prevShown = shown
			prevExpanded = exp
			if !shownChanged && !expChanged {
				return
			}
			kb := cx.Env().KeyboardHeight()
			if s.ReplaceKeyboard && shownChanged && kb > 0 {
				return
			}
			animate()
		})
	})

	back := core.NewSignal(cx, float32(0))
	cx.OnBackPressWith(func() bool { s.OnClose(); return true }, core.BackOptions{
		Takes: s.TakesBack,
		OnProgress: func(event core.BackProgress) {
			switch event.Phase {
			case core.BackGestureStart, core.BackGestureMove:
				if !cx.Env().ReduceMotion() && !dragging.GetUntracked() {
					back.Set(event.Progress)
				}
			case core.BackGestureCancel:
				if back.GetUntracked() > 0 {
					animate()
				}
				back.Set(0)
			case core.BackGestureFinish:
				back.Set(0)
			}
		},
	})
	liveH := func() core.Points {
		base := restH()
		if !dragging.Get() {
			return base * (1 - core.Points(back.Get()))
		}
		h := dragStartH - dragDelta.Get()
		maxH := fullH()
		if h > maxH {
			h = maxH + (h-maxH)*0.25
		}
		if h < 0 {
			h = 0
		}
		return h
	}

	onPan := func(e core.PanEvent) {
		if core.Untracked(cx, isSearching) {
			return
		}
		switch e.Phase {
		case core.GestureBegan:
			dragStartH = core.Untracked(cx, restH)
			dragging.Set(true)
			dragDelta.Set(0)
		case core.GestureChanged:
			dragDelta.Set(e.Translation.Y)
		case core.GestureEnded, core.GestureCancelled:
			if !dragging.GetUntracked() {
				return
			}
			dragging.Set(false)
			dragDelta.Set(0)
			if e.Phase == core.GestureCancelled {
				animate()
				return
			}
			peek := core.Untracked(cx, peekH)
			full := core.Untracked(cx, fullH)
			hasTwo := s.FullHeight != nil && full > peek+1
			dy := e.Translation.Y
			vy := e.Velocity.Y
			endH := dragStartH - dy

			if hasTwo {
				wasExpanded := dragStartH >= full-1
				if wasExpanded {
					mid := (peek + full) / 2
					if endH < mid || vy >= dockedSheetDetentVelocity {
						if s.OnExpand != nil {
							s.OnExpand(false)
						}
						animate()
						return
					}
					animate()
					return
				}
				// Started from peek.
				expandBy := min(core.Points(dockedSheetExpandThreshold), (full-peek)*0.3)
				if -dy >= expandBy || vy <= -dockedSheetDetentVelocity {
					if s.OnExpand != nil {
						s.OnExpand(true)
					}
					animate()
					return
				}
				if s.CloseOnSwipe && (dy >= peek*dockedSheetDismissRatio || vy >= dockedSheetDismissVelocity) {
					if s.OnClose != nil {
						s.OnClose()
					}
					return
				}
				animate()
				return
			}

			if s.CloseOnSwipe && (dy >= peek*dockedSheetDismissRatio || vy >= dockedSheetDismissVelocity) {
				if s.OnClose != nil {
					s.OnClose()
				}
				return
			}
			animate()
		}
	}

	panelNode := func(panelCx *core.Scope) core.Node {
		var kids []core.Node
		if s.Grabber {
			kids = append(kids, core.View{
				Role:      core.RoleButton,
				LabelFunc: s.GrabberLabelFunc,
				Style:     s.GrabberStyle,
				StyleFunc: s.GrabberStyleFunc,
				OnPress: func(core.PressEvent) {
					if s.FullHeight == nil || s.OnExpand == nil || core.Untracked(panelCx, isSearching) {
						return
					}
					s.OnExpand(!core.Untracked(panelCx, isExpanded))
				},
				Children: s.GrabberContent,
			})
		}
		kids = append(kids, s.Children...)

		canPan := s.CloseOnSwipe || s.FullHeight != nil
		v := core.View{
			TestID:    s.TestID,
			InertFunc: func() bool { return !panelCx.Present() },
			Style:     s.Style,
			StyleFunc: func() core.Style {
				var st core.Style
				if s.StyleFunc != nil {
					st = s.StyleFunc()
				}
				h := liveH()
				if !panelCx.Present() {
					h = 0
					st.Padding = core.Edges{}
					st.PaddingEnv = core.EnvEdges{}
					st.Borders = core.Edges{}
				}
				st.FlexShrink = core.NoShrink
				st.Height = core.Pt(h)
				if s.ReplaceKeyboard && !isSearching() && panelCx.Present() {
					// Pull the panel flush to the window bottom across the
					// parent's bottom safe area and the dock's EnvKeyboard
					// padding so flow height stays max(h, kb).
					kb := cx.Env().KeyboardHeight()
					var absorb core.Points
					if s.ParentSafeBottom {
						absorb = core.Insets(cx).Bottom
					}
					st.Margin.Bottom = -(absorb + min(h, kb))
				}
				return st
			},
			Children: kids,
		}
		if canPan {
			v.OnPan = onPan
			v.PanActivation = core.PanActivation{ActiveOffsetY: 8, FailOffsetX: 14}
			v.PanScrollHandoff = true
			if s.FullHeight != nil {
				v.PanScrollHandoffUpFunc = func() bool {
					return !isExpanded() && !isSearching()
				}
			}
		}
		return v
	}

	var panel core.Node
	if s.CloseHold > 0 {
		panel = retainedPresence(isShown, s.CloseHold, panelNode)
	} else {
		panel = core.Show{
			When: isShown,
			Then: panelNode,
		}
	}

	if s.Companion == nil {
		// Standalone docked drawer (e.g. userDeck): sits directly under its
		// companion sibling in the parent column and pushes it upward.
		return core.View{
			Ref:      &dockRef,
			Style:    core.Style{Direction: core.Column, FlexShrink: core.NoShrink},
			Children: []core.Node{panel},
		}
	}

	// Dock with Companion (e.g. composer + emoji panel): reserves only peek
	// height in flow so expanding past peek lifts Companion + panel upward via
	// negative top margin without resizing the timeline above.
	return core.View{
		Ref:           &dockRef,
		PointerEvents: core.PointerEventsBoxNone,
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:  core.Column,
				FlexShrink: core.NoShrink,
				ZIndex:     2,
			}
			if s.ReplaceKeyboard {
				st.PaddingEnv = core.EnvEdges{Bottom: core.EnvKeyboard}
			}
			if isShown() {
				h := liveH()
				peek := peekH()
				var extra core.Points
				if isSearching() {
					kb := cx.Env().KeyboardHeight()
					if total := h + kb; total > peek {
						extra = total - peek
					}
				} else if h > peek {
					extra = h - peek
				}
				if extra > 0 {
					st.Margin.Top = -extra
				}
			}
			return st
		},
		Children: []core.Node{s.Companion, panel},
	}
}
