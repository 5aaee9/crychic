// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

var snappyCurve = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}

const (
	motionMicro   = 120 * time.Millisecond
	motionPopover = 140 * time.Millisecond
	motionQuick   = 160 * time.Millisecond
	motionNormal  = 200 * time.Millisecond
	motionPane    = 220 * time.Millisecond
	motionNav     = 240 * time.Millisecond
	motionDataBar = 240 * time.Millisecond

	// Frame-rate caps for endless animations so high-refresh displays drop
	// to low-power pacing when nothing else moves.
	motionLoopFPS  = 30
	motionPulseFPS = 20
)

type motionDirection int8

const (
	// motionFromAbove starts slightly above its resting position (menus and
	// popovers opening downward from a trigger).
	motionFromAbove motionDirection = -1
	// motionFromBelow starts slightly below its resting position (popovers
	// opening upward from a bottom trigger).
	motionFromBelow motionDirection = 1
)

func motionTransitionBg() core.Transition {
	return core.Transition{
		Duration:   motionMicro,
		Easing:     snappyCurve,
		Properties: core.TransitionBackground,
	}
}

func motionTransitionBgOpacity() core.Transition {
	return core.Transition{
		Duration:   motionMicro,
		Easing:     snappyCurve,
		Properties: core.TransitionBackground | core.TransitionOpacity,
	}
}

func motionTransitionSwipeIndicator() core.Transition {
	return core.Transition{
		Duration:   motionMicro,
		Easing:     snappyCurve,
		Properties: core.TransitionBackground | core.TransitionTransform,
	}
}

func motionTransitionPopover() core.Transition {
	return core.Transition{
		Duration:   motionPopover,
		Easing:     snappyCurve,
		Properties: core.TransitionOpacity | core.TransitionTransform,
	}
}

func motionTransitionSuggest() core.Transition {
	return core.Transition{
		Duration:   motionMicro,
		Easing:     snappyCurve,
		Properties: core.TransitionOpacity | core.TransitionTransform,
	}
}

func motionTransitionDataBar() core.Transition {
	return core.Transition{
		Duration:   motionDataBar,
		Easing:     snappyCurve,
		Properties: core.TransitionLayout | core.TransitionBackground,
	}
}

func menuEnterStyle(dir motionDirection) core.Style {
	return core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.94, TranslateY: uiPt(core.Points(4 * dir))},
	}
}

func menuExitStyle() core.Style {
	return core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.97},
	}
}

func popoverEnterStyle(dir motionDirection) core.Style {
	return core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(core.Points(6 * dir))},
	}
}

func popoverExitStyle() core.Style {
	return core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.97},
	}
}
