// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"
	"sync/atomic"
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

func motionTransitionFloatingPill() core.Transition {
	return core.Transition{
		Duration:   motionQuick,
		Easing:     snappyCurve,
		Properties: core.TransitionBackground | core.TransitionBorder,
	}
}

// zeta ≈ 0.975 avoids overshoot on image zoom.
func motionZoomSpring() core.SpringConfig {
	return core.SpringConfig{Stiffness: 380, Damping: 38, Mass: 1}
}

var motionMatchSeq atomic.Uint64

// nextMotionMatchID scopes per-instance MatchIDs so sibling controls do not collide.
func nextMotionMatchID(prefix string) string {
	return prefix + "-" + strconv.FormatUint(motionMatchSeq.Add(1), 10)
}

func motionLayoutSpring(response time.Duration) core.LayoutTransition {
	return core.LayoutTransition{
		Curve:        core.LayoutSpring,
		Response:     response,
		DampingRatio: 0.96,
	}
}

func motionIndicatorLayoutAnim() core.LayoutAnimation {
	tr := motionLayoutSpring(160 * time.Millisecond)
	return core.LayoutAnimation{Update: &tr}
}

func motionPaneLayoutAnim() core.LayoutAnimation {
	tr := core.LayoutTransition{
		Curve:        core.LayoutSpring,
		Duration:     motionPane,
		DampingRatio: 1,
	}
	return core.LayoutAnimation{Update: &tr}
}

func motionSurfaceLayoutAnim() core.LayoutAnimation {
	create := core.LayoutTransition{
		Curve:    core.LayoutEaseOut,
		Property: core.LayoutOpacity,
		Duration: motionQuick,
	}
	update := motionLayoutSpring(180 * time.Millisecond)
	del := core.LayoutTransition{
		Curve:    core.LayoutEaseOut,
		Property: core.LayoutOpacity,
		Duration: motionPopover,
	}
	return core.LayoutAnimation{
		Create: &create,
		Update: &update,
		Delete: &del,
	}
}

// animateLayoutIn animates the next layout change within ref's subtree, or in
// the whole window when ref is nil.
func animateLayoutIn(cx *core.Scope, ref *core.Ref, anim core.LayoutAnimation) {
	if ref == nil {
		cx.AnimateLayout(anim)
		return
	}
	ref.AnimateLayout(anim)
}

// animateLayoutOnToggle schedules anim within ref when active() changes with
// guard() unchanged, avoiding layout animations across room or breakpoint
// switches.
func animateLayoutOnToggle[K comparable](cx *core.Scope, ref *core.Ref, active func() bool, guard func() K, anim func() core.LayoutAnimation) {
	prevActive := core.Untracked(cx, active)
	prevGuard := core.Untracked(cx, guard)
	cx.Effect(func() {
		curActive := active()
		curGuard := guard()
		cx.Untrack(func() {
			changed := curActive != prevActive
			sameGuard := curGuard == prevGuard
			prevActive = curActive
			prevGuard = curGuard
			if !changed || !sameGuard || cx.Env().ReduceMotion() {
				return
			}
			animateLayoutIn(cx, ref, anim())
		})
	})
}

// retainedPresence keeps the content beneath a separately animated surface
// until that surface finishes closing or fading in.
func retainedPresence(when func() bool, hold time.Duration, content func(*core.Scope) core.Node) core.Presence {
	return core.Presence{
		When:       when,
		Reversible: true,
		Then: func(cx *core.Scope) core.Node {
			timer := newScopeTimer(cx)
			cx.OnExit(func(done func()) {
				if hold <= 0 || cx.Env().ReduceMotion() {
					done()
					return
				}
				timer.After(hold, done)
			})
			cx.OnReturn(timer.Cancel)
			return content(cx)
		},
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

type presenceMotionSpec struct {
	enterDur   time.Duration
	exitDur    time.Duration
	enterY     core.Points // unscaled; scaled through uiPt when building the style
	enterScale float64     // 0 or 1 omits scale animation
}

func (spec presenceMotionSpec) style(progress *core.AnimatedValue) *core.AnimatedStyle {
	style := &core.AnimatedStyle{Opacity: progress}
	if spec.enterY != 0 {
		style.TranslateY = core.Interpolate(progress, core.Interpolation{
			Input:  []float64{0, 1},
			Output: []float64{float64(uiPt(spec.enterY)), 0},
		})
	}
	if spec.enterScale > 0 && spec.enterScale != 1 {
		style.Scale = core.Interpolate(progress, core.Interpolation{
			Input:  []float64{0, 1},
			Output: []float64{spec.enterScale, 1},
		})
	}
	return style
}

// Starting another timing on the same value reverses from the current pose.
// Re-entry uses the quicker-settling entrance curve, even halfway through an exit.
func animatedPresence(cx *core.Scope, when func() bool, spec presenceMotionSpec, content func(*core.Scope, *core.AnimatedStyle) core.Node) core.Presence {
	var initial float64
	if core.Untracked(cx, when) {
		initial = 1
	}
	return core.Presence{
		When:       when,
		Reversible: true,
		Then: func(cx *core.Scope) core.Node {
			progress := core.NewAnimatedValue(cx, initial)
			enter := func() {
				if spec.enterDur <= 0 || cx.Env().ReduceMotion() {
					progress.Set(1)
					return
				}
				cx.StartAnimation(core.Timing(progress, 1, core.TimingConfig{
					Duration: spec.enterDur,
					Easing:   core.BezierEasing(snappyCurve),
				}), nil)
			}
			if initial == 0 {
				enter()
			}
			initial = 0
			cx.OnReturn(enter)
			cx.OnExit(func(done func()) {
				if spec.exitDur <= 0 || cx.Env().ReduceMotion() {
					progress.Set(0)
					done()
					return
				}
				cx.StartAnimation(core.Timing(progress, 0, core.TimingConfig{
					Duration: spec.exitDur,
					Easing:   core.BezierEasing(core.EaseOut),
				}), func(finished bool) {
					if finished {
						done()
					}
				})
			})
			return content(cx, spec.style(progress))
		},
	}
}

func toastMotion() presenceMotionSpec {
	return presenceMotionSpec{
		enterDur:   motionNormal,
		exitDur:    motionQuick,
		enterY:     8,
		enterScale: 0.96,
	}
}

func floatingPillMotion() presenceMotionSpec {
	return presenceMotionSpec{
		enterDur:   motionQuick,
		exitDur:    motionPopover,
		enterY:     6,
		enterScale: 0.94,
	}
}

func typingStripMotion() presenceMotionSpec {
	return presenceMotionSpec{
		enterDur: motionQuick,
		exitDur:  motionPopover,
	}
}

// typingDotKeyframes drives a calm staggered opacity pulse across the three
// typing indicator dots at motionPulseFPS.
var typingDotKeyframes = core.CustomKeyframes(
	core.KeyframeStep{Offset: 0, Opacity: core.Alpha(0.3)},
	core.KeyframeStep{Offset: 0.35, Opacity: core.Alpha(0.95)},
	core.KeyframeStep{Offset: 0.7, Opacity: core.Alpha(0.3)},
	core.KeyframeStep{Offset: 1, Opacity: core.Alpha(0.3)},
)
