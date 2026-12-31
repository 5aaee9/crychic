// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

func (a *App) callStageControls(cx *core.Scope, floating, showFilmstrip func() bool) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		StyleFunc:     func() core.Style { return callStageControlsStyle(floating(), showFilmstrip()) },
		Children:      []core.Node{a.callStageControlBar(cx, floating)},
	}
}

func callStageControlsStyle(floating, showFilmstrip bool) core.Style {
	st := core.Style{
		FlexShrink:     core.NoShrink,
		Direction:      core.Row,
		JustifyContent: core.JustifyCenter,
		Padding:        core.Edges{Left: uiPt(12), Right: uiPt(12), Top: uiPt(4), Bottom: uiPt(10)},
	}
	if floating {
		st.Position = core.Absolute
		st.Left, st.Right, st.Bottom = core.Pt(0), core.Pt(0), core.Pt(0)
		if showFilmstrip {
			st.Bottom = core.Pt(uiPt(callFilmstripH + callFilmstripGap + callSpotlightPadY))
		}
	}
	return st
}
