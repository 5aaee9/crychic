// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

func navigationTitleStyle(cx *core.Scope) core.Style {
	s := core.Style{FontSize: uiPt(14.5), FontWeight: core.FontWeightBold, Color: theme.ColorText}
	switch cx.Env().OS() {
	case core.OSIOS, core.OSAndroid:
		s.FontSize = uiPt(15.5)
		s.FontWeight = core.FontWeightSemibold
	case core.OSMacOS, core.OSWindows:
		s.FontWeight = core.FontWeightSemibold
	}
	return s
}

// Only bars with intrinsic height can follow the full system text size.
func flexibleChromeMaxFontScale(cx *core.Scope) float32 {
	if touchInput(cx) {
		return 0
	}
	return chromeMaxFontScale
}

func paneTitle(cx *core.Scope, title func() string) core.Text {
	s := navigationTitleStyle(cx)
	s.FlexGrow, s.MinWidth = 1, core.Pt(0)
	return core.Text{ContentFunc: title, MaxLines: 1, MaxFontSizeMultiplier: chromeMaxFontScale, Style: s}
}

// Reserve each line independently of the visible glyphs: mixed-script text
// can measure differently when bold changes where it truncates.
func roomListLine(cx *core.Scope, size, height core.Points) core.Style {
	return core.Style{
		FlexGrow:   1,
		FlexShrink: core.Shrink(1),
		MinWidth:   core.Pt(0),
		Height:     core.Pt(uiPt(height) * core.Points(cx.Env().FontScale())),
		FontSize:   uiPt(size),
	}
}

func roomListHeading(cx *core.Scope) core.Style {
	s := roomListLine(cx, 14.5, 22)
	s.FontWeight = core.FontWeightMedium
	return s
}

func roomListPreview(cx *core.Scope) core.Style { return roomListLine(cx, 12.5, 19) }

func timestampStyle() core.Style {
	return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11.5), Color: theme.ColorTextSubtle}
}
