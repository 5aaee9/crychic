// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// headerBarHeight is the standard height of top bars across rooms,
	// dialogs, settings, threads, invites, and login.
	headerBarHeight core.Points = 48
	// headerBackInset is the left/top inset of a 32x32 back button inside a
	// 48pt header bar ((48-32)/2 = 8), keeping every back button aligned at
	// the exact same (8, 8) position.
	headerBackInset core.Points = 8
	// navSlideDuration matches single-pane push/pop navigation transitions.
	navSlideDuration = motionNav
)

// layoutMode classifies the window width into four adaptive tiers:
//
//   - layoutMobile: the room header fits at most one tool alongside the
//     overflow menu; single-pane room list/chat navigation and full-window
//     opt-in dialogs.
//   - layoutNarrow: wider than mobile, still single-pane room list/chat
//     navigation; dialogs stay centered cards.
//   - layoutHalf: room list and conversation show side-by-side; right sidebar
//     content opens in a popup (or replaces chat for threads).
//   - layoutFull: room list, conversation, and inline right sidebar all fit.
type layoutMode uint8

const (
	layoutMobile layoutMode = iota
	layoutNarrow
	layoutHalf
	layoutFull
)

func (m layoutMode) String() string {
	switch m {
	case layoutMobile:
		return "mobile"
	case layoutNarrow:
		return "narrow"
	case layoutHalf:
		return "half"
	case layoutFull:
		return "full"
	default:
		return "unknown"
	}
}

func (m layoutMode) isMobile() bool { return m == layoutMobile }

// isSinglePane reports whether only the room list or the conversation can be
// shown at once (mobile and narrow modes).
func (m layoutMode) isSinglePane() bool { return m <= layoutNarrow }

// allowsRightPane reports whether the inline right sidebar fits alongside the
// room list and conversation (full mode).
func (m layoutMode) allowsRightPane() bool { return m == layoutFull }

// singlePane identifies which pane is visible in single-pane layout modes
// (layoutMobile and layoutNarrow).
type singlePane string

const (
	paneRooms singlePane = "rooms"
	paneChat  singlePane = "chat"
)

const (
	// narrowLayoutMaxWidth is the smallest unscaled window width that fits the
	// room list and conversation side-by-side (layoutHalf).
	narrowLayoutMaxWidth core.Points = 720
	// halfLayoutMaxWidth is the smallest unscaled window width that fits the
	// inline right sidebar alongside the room list and conversation (layoutFull).
	halfLayoutMaxWidth core.Points = 1080
)

// mobileLayoutThreshold returns the smallest scaled window width at which the
// single-pane room header fits two toolbar tools alongside the overflow button.
// Below this width, at most one tool fits and the window is in layoutMobile.
func mobileLayoutThreshold() core.Points {
	byShare := (headerSinglePaneChrome - headerActionGap + 3*headerActionPitch) / (1 - headerTitleShare)
	byMinTitle := headerSinglePaneChrome + headerTitleMinW - headerActionGap + 3*headerActionPitch
	return core.Points(math.Ceil(float64(uiPt(max(byShare, byMinTitle)))))
}

func layoutModeForWidth(w core.Points) layoutMode {
	if w <= 0 {
		return layoutFull
	}
	switch {
	case w < mobileLayoutThreshold():
		return layoutMobile
	case w < uiPt(narrowLayoutMaxWidth):
		return layoutNarrow
	case w < uiPt(halfLayoutMaxWidth):
		return layoutHalf
	default:
		return layoutFull
	}
}

// logicalWidth is the width the window has for content.
func (a *App) logicalWidth() float32 {
	if a.rawWidth == nil {
		return 0
	}
	w := a.rawWidth.Get() - float32(a.verticalBar.taken())
	if w <= 0 {
		return 0
	}
	return w
}

func (a *App) layoutMode() layoutMode {
	if a.effectiveUIScale != nil {
		_ = a.effectiveUIScale.Get()
	}
	return layoutModeForWidth(core.Points(a.logicalWidth()))
}

func (a *App) isMobileLayout() bool { return a.layoutMode().isMobile() }

func (a *App) isSinglePane() bool { return a.layoutMode().isSinglePane() }

func (a *App) allowsRightPane() bool { return a.layoutMode().allowsRightPane() }

func navSlideTransition() core.Transition {
	return core.Transition{
		Duration:   navSlideDuration,
		Easing:     snappyCurve,
		Properties: core.TransitionTransform | core.TransitionOpacity,
	}
}

// pushPopBack wires Android 14+ predictive back into pushPopStack and
// pushPopOverlay so swiping back smoothly previews the moving layer over the
// uncovered layer and pops without double-animating on completion.
type pushPopBack struct {
	onBack  func()
	canBack func() bool
}

// wirePushPopBack registers Android 14+ predictive back for a push/pop layer
// pair and returns a transition getter that suppresses the Go slide-out once
// the platform's predictive-back gesture already animated the pop.
func wirePushPopBack(
	cx *core.Scope,
	active func() bool,
	back pushPopBack,
	pushedRef, baseRef, scrimRef *core.Ref,
	instant *bool,
) func() core.Transition {
	navTransition := navSlideTransition()
	if back.onBack != nil {
		reset := newScopeTimer(cx)
		canPop := func() bool {
			return active() && (back.canBack == nil || back.canBack())
		}
		cx.OnBackPressWith(func() bool {
			if !canPop() {
				return false
			}
			back.onBack()
			return true
		}, core.BackOptions{
			Takes: canPop,
			Preview: func() (moving, uncovered, scrim *core.Ref) {
				return pushedRef, baseRef, scrimRef
			},
			Previewed: func() {
				*instant = true
				back.onBack()
				reset.After(0, func() { *instant = false })
			},
		})
	}
	return func() core.Transition {
		if *instant {
			return core.Transition{}
		}
		return navTransition
	}
}

func pushPopBaseAndScrim(
	box core.LayoutBox,
	covered func() bool,
	baseRef, scrimRef *core.Ref,
	transition func() core.Transition,
	baseNode core.Node,
) (core.Node, core.Node) {
	base := core.View{
		Ref:       baseRef,
		InertFunc: covered,
		StyleFunc: func() core.Style {
			tx := core.Points(0)
			pe := core.PointerEventsAuto
			if covered() {
				tx = -box.Width() * 0.28
				pe = core.PointerEventsNone
			}
			return core.Style{
				Position:      core.Absolute,
				Left:          core.Pt(0),
				Top:           core.Pt(0),
				Width:         core.Pct(100),
				Height:        core.Pct(100),
				PointerEvents: pe,
				Transform:     core.Transform{TranslateX: tx},
				Transition:    transition(),
			}
		},
		Children: []core.Node{baseNode},
	}
	scrim := core.View{
		Ref:           scrimRef,
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			op := core.Alpha(0)
			if covered() {
				op = core.Alpha(1)
			}
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(0),
				Top:        core.Pt(0),
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Background: core.RGBA(0x000000, 0.28),
				Opacity:    op,
				Transition: transition(),
			}
		},
	}
	return base, scrim
}

// pushPopStack layers pushedNode over baseNode with horizontal right-edge
// push/pop navigation (both layers stay mounted, as in single-pane room list
// and conversation navigation).
func (a *App) pushPopStack(cx *core.Scope, pushed func() bool, baseNode, pushedNode core.Node, back pushPopBack) core.Node {
	baseRef, scrimRef, pushedRef := new(core.Ref), new(core.Ref), new(core.Ref)
	var skipTransition bool
	transition := wirePushPopBack(cx, pushed, back, pushedRef, baseRef, scrimRef, &skipTransition)

	return core.LayoutBuilder{
		Style: core.Style{
			FlexGrow:  1,
			Width:     core.Pct(100),
			Height:    core.Pct(100),
			MinHeight: core.Pt(0),
			Position:  core.Relative,
			Overflow:  core.Hidden,
		},
		Build: func(_ *core.Scope, box core.LayoutBox) core.Node {
			baseLayer, scrimLayer := pushPopBaseAndScrim(box, pushed, baseRef, scrimRef, transition, baseNode)
			return core.Group{
				baseLayer,
				scrimLayer,
				core.View{
					Ref:       pushedRef,
					InertFunc: func() bool { return !pushed() },
					StyleFunc: func() core.Style {
						tx := core.Points(0)
						pe := core.PointerEventsAuto
						if !pushed() {
							tx = box.Width()
							pe = core.PointerEventsNone
						}
						return core.Style{
							Position:      core.Absolute,
							Left:          core.Pt(0),
							Top:           core.Pt(0),
							Width:         core.Pct(100),
							Height:        core.Pct(100),
							PointerEvents: pe,
							Background:    a.roles().View,
							Transform:     core.Transform{TranslateX: tx},
							Transition:    transition(),
						}
					},
					Children: []core.Node{pushedNode},
				},
			}
		},
	}
}

// closeMobilePopupInstant runs closeFn while suppressing mobile fullscreen
// popup slide-out animations, so a replaced popup disappears immediately
// instead of sliding rightward across an incoming page.
func (a *App) closeMobilePopupInstant(closeFn func()) {
	if !a.isMobileLayout() {
		closeFn()
		return
	}
	a.popupInstantCloseGen++
	closeFn()
}

// pushPopOverlay slides pushedNode in from the right edge over baseNode when
// pushed() becomes true, and slides it back out to the right before unmounting
// it once the exit motion finishes.
func (a *App) pushPopOverlay(cx *core.Scope, pushed func() bool, baseNode core.Node, pushedNode func(*core.Scope) core.Node, back pushPopBack) core.Node {
	baseRef, scrimRef, pushedRef := new(core.Ref), new(core.Ref), new(core.Ref)
	var instantPop bool
	transition := wirePushPopBack(cx, pushed, back, pushedRef, baseRef, scrimRef, &instantPop)

	prevPushed := core.Untracked(cx, pushed)
	startedPushed := prevPushed
	cx.Effect(func() {
		want := pushed()
		cx.Untrack(func() {
			if want != prevPushed && cx.Env().KeyboardHeight() > 0 {
				cx.DismissKeyboard()
			}
			prevPushed = want
		})
	})

	navTiming := core.KeyframeTiming{Duration: navSlideDuration, Easing: core.BezierEasing(snappyCurve)}

	return core.LayoutBuilder{
		Style: core.Style{
			FlexGrow:  1,
			Width:     core.Pct(100),
			Height:    core.Pct(100),
			MinHeight: core.Pt(0),
			Position:  core.Relative,
			Overflow:  core.Hidden,
		},
		Build: func(_ *core.Scope, box core.LayoutBox) core.Node {
			baseLayer, scrimLayer := pushPopBaseAndScrim(box, pushed, baseRef, scrimRef, transition, baseNode)
			return core.Group{
				baseLayer,
				scrimLayer,
				core.Presence{
					When:       pushed,
					Reversible: true,
					Then: func(overlayCx *core.Scope) core.Node {
						skipEnter := startedPushed
						startedPushed = false
						var enter *core.MotionSpec
						if !skipEnter && !core.Untracked(overlayCx, overlayCx.Env().ReduceMotion) {
							w := float64(core.Untracked(overlayCx, box.Width))
							enter = &core.MotionSpec{
								Tracks: []core.MotionTrack{{Channel: core.MotionTranslateX, Stops: core.Stops(w, 0)}},
								Timing: navTiming,
							}
						}
						m := core.NewMotion(overlayCx, enter)
						overlayCx.OnExit(func(done func()) {
							if instantPop || core.Untracked(overlayCx, overlayCx.Env().ReduceMotion) {
								done()
								return
							}
							w := float64(core.Untracked(overlayCx, box.Width))
							m.Play(core.MotionSpec{
								Tracks: []core.MotionTrack{{Channel: core.MotionTranslateX, Stops: core.Stops(w)}},
								Timing: navTiming,
							}, func(bool) { done() })
						})
						overlayCx.OnReturn(func() {
							m.Play(core.MotionSpec{
								Tracks: []core.MotionTrack{{Channel: core.MotionTranslateX, Stops: core.Stops(0)}},
								Timing: navTiming,
							}, nil)
						})
						return core.View{
							Ref:       pushedRef,
							InertFunc: func() bool { return !overlayCx.Present() },
							StyleFunc: func() core.Style {
								pe := core.PointerEventsAuto
								if !overlayCx.Present() {
									pe = core.PointerEventsNone
								}
								return core.Style{
									Position:      core.Absolute,
									Left:          core.Pt(0),
									Top:           core.Pt(0),
									Width:         core.Pct(100),
									Height:        core.Pct(100),
									PointerEvents: pe,
									Background:    a.roles().View,
									Animated:      m.Style(),
								}
							},
							Children: []core.Node{pushedNode(overlayCx)},
						}
					},
				},
			}
		},
	}
}
