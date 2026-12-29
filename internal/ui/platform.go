// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

// touchInput reports whether cx's input is touch rather than a mouse: off
// the desktops, or on one whose mouse acts as touch (desktop.SetMouseAsTouch),
// which makes the pointer coarse.
func touchInput(cx *core.Scope) bool {
	e := cx.Env()
	return !e.Desktop() || e.Pointer() == core.PointerCoarse
}

// hardwareKeyboard reports whether cx has a physical keyboard, which settings
// bound to a key need.
func hardwareKeyboard(cx *core.Scope) bool { return cx.Env().HardwareKeyboard() }

// isMobilePlatform reports whether cx is running on Android or iOS.
func isMobilePlatform(cx *core.Scope) bool {
	if cx == nil {
		return false
	}
	switch cx.Env().OS() {
	case core.OSAndroid, core.OSIOS:
		return true
	}
	return false
}

// canQuit reports whether the app can end itself. On iOS only the user closes
// an app, so a Quit button there would do nothing.
func canQuit(cx *core.Scope) bool { return cx.Env().OS() != core.OSIOS }

const minTouchTarget core.Points = 44

// touchHitSlop expands a compact square control of unscaled size base to at
// least a 44pt touch target when running with touch input.
func touchHitSlop(cx *core.Scope, base core.Points) core.Edges {
	if cx == nil || !touchInput(cx) {
		return core.Edges{}
	}
	pad := (minTouchTarget - uiPt(base)) / 2
	if pad <= 0 {
		return core.Edges{}
	}
	return core.All(pad)
}

// rowTouchHitSlop expands a compact button inside a horizontal row with gap
// between siblings: vertically to 44pt, horizontally capped to half the gap so
// neighboring buttons do not steal touches from each other.
func rowTouchHitSlop(cx *core.Scope, base, gap core.Points) core.Edges {
	if cx == nil || !touchInput(cx) {
		return core.Edges{}
	}
	padY := (minTouchTarget - uiPt(base)) / 2
	if padY <= 0 {
		return core.Edges{}
	}
	padX := min(padY, uiPt(gap)/2)
	return edgesXY(padX, padY)
}

// timelineScrollBehavior configures keyboard dismissal and tap handling for
// chat and thread timelines. iOS tracks the finger interactively down into the
// software keyboard; Android dismisses on drag.
func timelineScrollBehavior(cx *core.Scope) core.ScrollBehavior {
	mode := core.KeyboardDismissOnDrag
	if cx != nil && cx.Env().OS() == core.OSIOS {
		mode = core.KeyboardDismissInteractive
	}
	return core.ScrollBehavior{
		KeyboardDismissMode:       mode,
		KeyboardShouldPersistTaps: core.KeyboardTapsHandled,
	}
}

// listDismissScrollBehavior dismisses the software keyboard on drag for
// browsing and search lists while keeping interactive row taps handled.
func listDismissScrollBehavior() core.ScrollBehavior {
	return core.ScrollBehavior{
		KeyboardDismissMode:       core.KeyboardDismissOnDrag,
		KeyboardShouldPersistTaps: core.KeyboardTapsHandled,
	}
}
