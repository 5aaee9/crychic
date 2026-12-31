// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

func (a *App) bindTitleBar(cx *core.Scope) {
	if cx.Env().OS() != core.OSMacOS {
		return
	}
	scale := core.NewMemo(cx, func() core.Points {
		if !a.workspaceShown() || a.addingAccount.Get() || a.isSinglePane() {
			return 0
		}
		return core.Points(a.effectiveUIScale.Get())
	})
	cx.Effect(func() {
		if factor := scale.Get(); factor > 0 {
			desktop.SetWindowControls(cx, railWindowControls(spaceRailWidth*factor))
			desktop.SetTitleBar(cx, desktop.TitleBarHidden, headerBarHeight*factor)
		} else {
			desktop.SetTitleBar(cx, desktop.TitleBarDefault, 0)
			desktop.SetWindowControls(cx, desktop.WindowControls{})
		}
	})
}

func windowDragHandle(cx *core.Scope) core.DesktopViewProps {
	if cx.Env().OS() == core.OSMacOS {
		return core.DesktopViewProps{WindowDrag: core.WindowDragOn}
	}
	return core.DesktopViewProps{}
}

func railWindowControls(width core.Points) desktop.WindowControls {
	const diameter core.Points = 12
	// Share the remaining width between two margins and two gaps. At
	// larger scales keep the buttons together and grow only the margins.
	spare := width - 3*diameter
	gap := min(spare/4, 6)
	return desktop.WindowControls{
		TrafficLights:    core.Point{X: spare/2 - gap},
		TrafficLightSize: diameter,
		TrafficLightGap:  gap,
	}
}

func (a *App) sidebarTitleInset(cx *core.Scope) core.Edges {
	bar := desktop.TitleBar(cx)
	if bar.Left == 0 || !a.isSpaceRailCollapsed() {
		return core.Edges{}
	}
	if a.clampedLeftRoomWidth()+uiPt(spaceRailWidth)-bar.Left < uiPt(minLeftRoomWidth+adwIconButtonSize) {
		return core.Edges{Top: bar.Top}
	}
	return core.Edges{Left: bar.Left}
}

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
