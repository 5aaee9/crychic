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
