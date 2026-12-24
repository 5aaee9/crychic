// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"time"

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
	navSlideDuration = 240 * time.Millisecond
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

func (a *App) logicalWidth() float32 {
	if a.rawWidth == nil {
		return 0
	}
	w := a.rawWidth.Get()
	if w <= 0 {
		return 0
	}
	return w
}

func (a *App) layoutMode() layoutMode {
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

func (a *App) pushPopSlideWidth(cx *core.Scope, measured *core.Signal[core.Points]) core.Points {
	if measured != nil {
		if w := measured.Get(); w > 0 {
			return w
		}
	}
	if w := cx.Env().Window().Width; w > 0 {
		return w
	}
	return uiPt(480)
}

// pushPopStack layers pushedNode over baseNode with horizontal right-edge
// push/pop navigation (both layers stay mounted, as in single-pane room list
// and conversation navigation).
func (a *App) pushPopStack(cx *core.Scope, pushed func() bool, baseNode, pushedNode core.Node) core.Node {
	navTransition := navSlideTransition()
	width := core.NewSignal[core.Points](cx, 0)
	return core.View{
		OnLayout: func(b core.Bounds) {
			if b.Size.Width > 0 {
				width.Set(b.Size.Width)
			}
		},
		Style: core.Style{
			FlexGrow:  1,
			Width:     core.Pct(100),
			Height:    core.Pct(100),
			MinHeight: core.Pt(0),
			Position:  core.Relative,
			Overflow:  core.Hidden,
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					tx := core.Points(0)
					op := core.Alpha(1)
					pe := core.PointerEventsAuto
					if pushed() {
						tx = -a.pushPopSlideWidth(cx, width) * 0.28
						op = core.Alpha(0.6)
						pe = core.PointerEventsNone
					}
					return core.Style{
						Position:      core.Absolute,
						Left:          core.Pt(0),
						Top:           core.Pt(0),
						Width:         core.Pct(100),
						Height:        core.Pct(100),
						Opacity:       op,
						PointerEvents: pe,
						Transform:     core.Transform{TranslateX: tx},
						Transition:    navTransition,
					}
				},
				Children: []core.Node{baseNode},
			},
			core.View{
				StyleFunc: func() core.Style {
					tx := core.Points(0)
					op := core.Alpha(1)
					pe := core.PointerEventsAuto
					if !pushed() {
						tx = a.pushPopSlideWidth(cx, width)
						op = core.Alpha(0.95)
						pe = core.PointerEventsNone
					}
					return core.Style{
						Position:      core.Absolute,
						Left:          core.Pt(0),
						Top:           core.Pt(0),
						Width:         core.Pct(100),
						Height:        core.Pct(100),
						Opacity:       op,
						PointerEvents: pe,
						Background:    a.roles().View,
						Transform:     core.Transform{TranslateX: tx},
						Transition:    navTransition,
					}
				},
				Children: []core.Node{pushedNode},
			},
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
// it once the exit transition finishes.
func (a *App) pushPopOverlay(cx *core.Scope, pushed func() bool, baseNode core.Node, pushedNode func(*core.Scope) core.Node) core.Node {
	navTransition := navSlideTransition()
	width := core.NewSignal[core.Points](cx, 0)
	initPushed := pushed()
	mounted := core.NewSignal(cx, initPushed)
	entered := core.NewSignal(cx, initPushed)
	baseHidden := core.NewSignal(cx, initPushed)

	cx.Effect(func() {
		want := pushed()
		cx.Untrack(func() {
			if want != initPushed && cx.Env().KeyboardHeight() > 0 {
				cx.DismissKeyboard()
			}
			initPushed = want
			still := cx.Env().ReduceMotion()
			if want {
				scheduleHideBase := func() {
					cx.AfterFunc(navSlideDuration, func() {
						if pushed() && entered.GetUntracked() {
							baseHidden.Set(true)
						}
					})
				}
				if !mounted.GetUntracked() {
					entered.Set(still)
					baseHidden.Set(still)
					mounted.Set(true)
					if !still {
						enter := func() {
							if pushed() && !entered.GetUntracked() {
								entered.Set(true)
								scheduleHideBase()
							}
						}
						cx.RequestAnimationFrame(func(time.Time) { enter() })
						cx.AfterFunc(16*time.Millisecond, enter)
					}
				} else {
					entered.Set(true)
					if still {
						baseHidden.Set(true)
					} else {
						scheduleHideBase()
					}
				}
				return
			}
			baseHidden.Set(false)
			if !mounted.GetUntracked() {
				return
			}
			if still || !entered.GetUntracked() {
				entered.Set(false)
				mounted.Set(false)
				return
			}
			entered.Set(false)
			cx.AfterFunc(navSlideDuration, func() {
				if !pushed() && !entered.GetUntracked() {
					mounted.Set(false)
				}
			})
		})
	})

	return core.View{
		OnLayout: func(b core.Bounds) {
			if b.Size.Width > 0 {
				width.Set(b.Size.Width)
			}
		},
		Style: core.Style{
			FlexGrow:  1,
			Width:     core.Pct(100),
			Height:    core.Pct(100),
			MinHeight: core.Pt(0),
			Position:  core.Relative,
			Overflow:  core.Hidden,
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					tx := core.Points(0)
					op := core.Alpha(1)
					pe := core.PointerEventsAuto
					if entered.Get() {
						tx = -a.pushPopSlideWidth(cx, width) * 0.28
						op = core.Alpha(0.6)
						pe = core.PointerEventsNone
					}
					st := core.Style{
						Position:      core.Absolute,
						Left:          core.Pt(0),
						Top:           core.Pt(0),
						Width:         core.Pct(100),
						Height:        core.Pct(100),
						Opacity:       op,
						PointerEvents: pe,
						Transform:     core.Transform{TranslateX: tx},
						Transition:    navTransition,
					}
					if baseHidden.Get() {
						st.Display = core.DisplayNone
					}
					return st
				},
				Children: []core.Node{baseNode},
			},
			core.Show{
				When: mounted.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						OnTransitionEnd: func() {
							if pushed() {
								if entered.GetUntracked() {
									baseHidden.Set(true)
								}
								return
							}
							mounted.Set(false)
						},
						StyleFunc: func() core.Style {
							tx := core.Points(0)
							op := core.Alpha(1)
							pe := core.PointerEventsAuto
							if !entered.Get() {
								tx = a.pushPopSlideWidth(cx, width)
								op = core.Alpha(0.95)
								pe = core.PointerEventsNone
							}
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Width:         core.Pct(100),
								Height:        core.Pct(100),
								Opacity:       op,
								PointerEvents: pe,
								Background:    a.roles().View,
								Transform:     core.Transform{TranslateX: tx},
								Transition:    navTransition,
							}
						},
						Children: []core.Node{pushedNode(cx)},
					}
				},
			},
		},
	}
}
