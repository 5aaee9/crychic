// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

// backMouseButton goes back when e is the mouse's back button, as Escape
// does: the topmost menu or dialog closes first, then the thread page, then
// the last jump in the room, then the room for the room list. It reports
// whether it took e.
//
// A mouse button goes only to the innermost view under the pointer that
// hears mouse buttons, and a platform goes back on its own only when no view
// heard the press (and Linux never does). So the root view and every view
// that hears mouse buttons pass e here first.
func (a *App) backMouseButton(cx *core.Scope, e core.MouseButtonEvent) bool {
	if e.Button != core.MouseButtonBack {
		return false
	}
	a.noteInput()
	core.TriggerBack(cx)
	return true
}
