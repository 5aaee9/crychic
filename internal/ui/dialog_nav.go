// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// HeaderHidden is fixed at mount. Keep the same header owner across rotation
// so the stack and its scroll positions survive the move to a card.
func (a *App) nativeDialogHeaders(cx *core.Scope) bool {
	return core.Untracked(cx, func() bool {
		env := cx.Env()
		return env.OS() == core.OSIOS && !env.Simulated() && env.Idiom() == core.IdiomPhone &&
			env.VerticalBarEdge() == core.VerticalBarUnspecified && a.isMobileLayout()
	})
}

func (a *App) useNativeDialogHeader(screen *base.NavPage, closePopup func()) {
	screen.HeaderHidden = false
	screen.HeaderRight = core.Show{
		When: func() bool { return !a.isMobileLayout() },
		Then: func(cx *core.Scope) core.Node { return a.adwCloseButton(cx, closePopup) },
	}
}

// dialogNav keeps a root page mounted under the dialog's subpages.
type dialogNav[R comparable] struct {
	cx    *core.Scope
	stack *base.Nav[R]
}

func newDialogNav[R comparable](cx *core.Scope, root R) *dialogNav[R] {
	return &dialogNav[R]{cx: cx, stack: base.NewNav(cx, root)}
}

func (nav *dialogNav[R]) Routes() []R { return nav.stack.Routes() }

func (nav *dialogNav[R]) Current() R {
	routes := nav.Routes()
	return routes[len(routes)-1]
}

// Depth counts the root, which base.Nav.Depth excludes.
func (nav *dialogNav[R]) Depth() int { return nav.stack.Depth() + 1 }

func (nav *dialogNav[R]) CanPop() bool { return nav.Depth() > 1 }

func (nav *dialogNav[R]) Push(route R) {
	if core.Untracked(nav.cx, nav.Current) != route {
		nav.stack.Push(route)
	}
}

func (nav *dialogNav[R]) Pop() bool {
	if !core.Untracked(nav.cx, nav.CanPop) {
		return false
	}
	nav.stack.Pop(1)
	return true
}

func (nav *dialogNav[R]) Reset(root R) { nav.ResetTo(root) }

// ResetTo reconciles a root-first path in one update, retaining matching pages.
// An empty path returns to the existing root.
func (nav *dialogNav[R]) ResetTo(routes ...R) {
	if len(routes) == 0 {
		nav.stack.PopToRoot()
		return
	}
	if !slices.Equal(core.Untracked(nav.cx, nav.Routes), routes) {
		nav.stack.SetRoutesKeeping(func(a, b R) bool { return a == b }, routes...)
	}
}

func (nav *dialogNav[R]) View(page func(*core.Scope, R) base.NavPage) core.Node {
	return nav.viewWithHeaders(func(cx *core.Scope, route R) base.NavPage {
		screen := page(cx, route)
		screen.HeaderHidden = true
		return screen
	})
}

// The style transition applies to page styles; nsgo owns stack slides,
// interactive pops and reduced motion.
func (nav *dialogNav[R]) viewWithHeaders(page func(*core.Scope, R) base.NavPage) core.Node {
	pageStyle := core.Style{
		FlexGrow:   1,
		MinHeight:  core.Pt(0),
		Direction:  core.Column,
		Transition: navSlideTransition(),
	}
	return nav.stack.Stack(
		core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative},
		func(cx *core.Scope, route R, _ func() int) base.NavPage {
			screen := page(cx, route)
			screen.Style = pageStyle.Merge(screen.Style)
			return screen
		},
	)
}

// Direct cancellation follows the same rule as Back. Explicit close stays direct.
func (nav *dialogNav[R]) OnOpenChange(closePopup func()) func(bool, base.Reason) {
	return func(open bool, reason base.Reason) {
		if open || reason == base.ReasonCancel && nav.Pop() {
			return
		}
		closePopup()
	}
}
