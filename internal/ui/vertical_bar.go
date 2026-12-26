// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

// verticalBar is the strip down one side of an iPhone Duo that holds the
// clock and the signal. The safe area keeps content out of it.
type verticalBar struct {
	// width is what the strip takes of the window, 0 without one.
	width *core.Memo[core.Points]
}

func (b *verticalBar) init(cx *core.Scope) {
	env := cx.Env()
	b.width = core.NewMemo(cx, func() core.Points {
		if env.VerticalBarEdge() == core.VerticalBarUnspecified {
			return 0
		}
		safe := env.SafeArea()
		return safe.Left + safe.Right
	})
}

// taken is how much of the window the strip takes from the content.
func (b *verticalBar) taken() core.Points {
	if b.width == nil {
		return 0
	}
	return b.width.Get()
}
