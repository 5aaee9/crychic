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

// animateLayoutOnToggle schedules anim when active() changes with guard()
// unchanged, avoiding layout animations across room or breakpoint switches.
func animateLayoutOnToggle[K comparable](cx *core.Scope, active func() bool, guard func() K, anim func() core.LayoutAnimation) {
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
			cx.AnimateLayout(anim())
		})
	})
}

// newRetainedMount delays unmounting by hold when when() turns false so
// collapsing panes keep their content mounted until the close transition ends.
func newRetainedMount(cx *core.Scope, when func() bool, hold time.Duration) *core.Signal[bool] {
	mounted := core.NewSignal(cx, core.Untracked(cx, when))
	var stop func() bool
	cancel := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	cx.Cleanup(cancel)
	cx.Effect(func() {
		open := when()
		cx.Untrack(func() {
			cancel()
			if open {
				mounted.Set(true)
				return
			}
			if !mounted.GetUntracked() {
				return
			}
			if cx.Env().ReduceMotion() || hold <= 0 {
				mounted.Set(false)
				return
			}
			stop = cx.AfterFunc(hold, func() {
				stop = nil
				if !core.Untracked(cx, when) {
					mounted.Set(false)
				}
			})
		})
	})
	return mounted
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

type mountedMotionSpec struct {
	enterDur   time.Duration
	exitDur    time.Duration
	enterY     core.Points // unscaled; scaled through uiPt when building the style
	enterScale float64     // 0 or 1 omits scale animation
}

// mountedMotion drives a single-slot mount/unmount animation that reverses in
// place on mid-exit re-entry instead of spawning a duplicate sibling.
type mountedMotion struct {
	mounted *core.Signal[bool]
	showing *core.Signal[bool]
	style   *core.AnimatedStyle
}

func newMountedMotion(cx *core.Scope, when func() bool, spec mountedMotionSpec) mountedMotion {
	initShown := core.Untracked(cx, when)
	mounted := core.NewSignal(cx, initShown)
	showing := core.NewSignal(cx, initShown)
	startVal := 0.0
	if initShown {
		startVal = 1
	}
	progress := core.NewAnimatedValue(cx, startVal)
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

	var run *core.AnimationRun
	cx.Effect(func() {
		show := when()
		cx.Untrack(func() {
			reduce := cx.Env().ReduceMotion()
			if show {
				wasMounted := mounted.GetUntracked()
				wasShowing := showing.GetUntracked()
				showing.Set(true)
				mounted.Set(true)
				if wasMounted && wasShowing {
					return
				}
				if run != nil {
					run.Stop()
					run = nil
				}
				if reduce || spec.enterDur <= 0 {
					progress.Set(1)
					return
				}
				if !wasMounted {
					progress.Set(0)
				}
				run = cx.StartAnimation(core.Timing(progress, 1, core.TimingConfig{
					Duration: spec.enterDur,
					Easing:   core.BezierEasing(snappyCurve),
				}), nil)
				return
			}
			showing.Set(false)
			if !mounted.GetUntracked() {
				return
			}
			if run != nil {
				run.Stop()
				run = nil
			}
			if reduce || spec.exitDur <= 0 {
				progress.Set(0)
				mounted.Set(false)
				return
			}
			run = cx.StartAnimation(core.Timing(progress, 0, core.TimingConfig{
				Duration: spec.exitDur,
				Easing:   core.BezierEasing(core.EaseOut),
			}), func(finished bool) {
				if finished && !showing.GetUntracked() {
					mounted.Set(false)
				}
			})
		})
	})

	return mountedMotion{
		mounted: mounted,
		showing: showing,
		style:   style,
	}
}

func toastMountedMotion() mountedMotionSpec {
	return mountedMotionSpec{
		enterDur:   motionNormal,
		exitDur:    motionQuick,
		enterY:     8,
		enterScale: 0.96,
	}
}

func floatingPillMountedMotion() mountedMotionSpec {
	return mountedMotionSpec{
		enterDur:   motionQuick,
		exitDur:    motionPopover,
		enterY:     6,
		enterScale: 0.94,
	}
}

func typingStripMountedMotion() mountedMotionSpec {
	return mountedMotionSpec{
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
