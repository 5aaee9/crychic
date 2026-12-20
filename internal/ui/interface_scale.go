// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

// interfaceScaleBits holds the interface scale factor as float32 bits; zero
// stands for 1. NSGo scales nothing itself, so every size the interface
// writes down passes through uiPt.
var interfaceScaleBits atomic.Uint32

// uiScale returns the interface scale factor, 1 at 100%.
func uiScale() float32 {
	if b := interfaceScaleBits.Load(); b != 0 {
		return math.Float32frombits(b)
	}
	return 1
}

// uiPt scales a size the interface writes down by the interface scale.
func uiPt(v core.Points) core.Points { return v * core.Points(uiScale()) }

func setUIScale(pct int) {
	interfaceScaleBits.Store(math.Float32bits(float32(config.NormalizeInterfaceScale(pct)) / 100))
}

func (a *App) interfaceScalePct() int {
	if a.interfaceScale == nil {
		return config.DefaultInterfaceScale
	}
	return a.interfaceScale.Get()
}

// setInterfaceScale saves pct and builds the interface again at that scale.
func (a *App) setInterfaceScale(pct int) {
	pct = config.NormalizeInterfaceScale(pct)
	if a.interfaceScale.GetUntracked() == pct {
		return
	}
	setUIScale(pct)
	gap := uiPt(core.Points(config.NormalizeChatMessageGroupGap(a.chatMessageGroupGap.GetUntracked())))
	a.chatView.reflow(func(l *chatLayout) bool {
		if !l.SetMessageGroupGap(gap) {
			l.InvalidateUnmountedHeights()
		}
		return true
	})
	a.interfaceScale.Set(pct)
	a.prefsStore.Save(func(p *config.Preferences) { p.InterfaceScale = pct })
}
