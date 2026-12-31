// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

// verticalBar is the strip down one side of an iPhone Duo that holds the
// clock and the signal. The safe area keeps content out of it, and apps put
// their back button in it, below the clock.
type verticalBar struct {
	// width is what the strip takes of the window, 0 without one.
	width *core.Memo[core.Points]
	// back is the corner of the back button in the window, zero while unknown.
	back *core.Signal[core.Point]
}

// barBackSize is the diameter of a system app's back button in the strip,
// which does not grow with the interface scale.
const barBackSize core.Points = 48

// followBarBack reports where the back button goes in the strip on edge, now
// and whenever the system moves it, until stop. It is nil where no system has
// such a strip. Tests replace it.
var followBarBack = systemBarBack

func (b *verticalBar) init(cx *core.Scope) {
	env := cx.Env()
	b.width = core.NewMemo(cx, func() core.Points {
		if env.VerticalBarEdge() == core.VerticalBarUnspecified {
			return 0
		}
		safe := env.SafeArea()
		return safe.Left + safe.Right
	})
	b.back = core.NewSignal(cx, core.Point{})
	if followBarBack == nil {
		return
	}

	var followed core.VerticalBarEdge
	stop := func() {}
	cx.Cleanup(func() { stop() })
	cx.Effect(func() {
		// A window has no strip while it folds or unfolds, then the same one.
		edge := env.VerticalBarEdge()
		if edge == core.VerticalBarUnspecified || edge == followed {
			return
		}
		stop()
		followed = edge
		b.back.Set(core.Point{})
		stop = followBarBack(edge, func(at core.Point) {
			cx.Post(func() { b.back.Set(at) })
		})
	})
}

// taken is how much of the window the strip takes from the content.
func (b *verticalBar) taken() core.Points {
	if b.width == nil {
		return 0
	}
	return b.width.Get()
}

// holdsBack reports whether the back button goes in the strip. Pages keep
// their own until the system says where.
func (b *verticalBar) holdsBack() bool {
	return b.taken() > 0 && b.back.Get() != core.Point{}
}

// barBack puts the way back from the page in front in the strip while when
// holds. It lies over the window, so the page need not reach there.
func (a *App) barBack(when func() bool, label func() string, back func()) core.Node {
	if followBarBack == nil {
		return nil
	}
	button := core.Presence{
		When: func() bool { return a.verticalBar.holdsBack() && when() },
		Then: func(cx *core.Scope) core.Node {
			enter, leave := core.FadeIn.Spec(), core.FadeOut.Spec()
			enter.Timing.Duration, leave.Timing.Duration = navSlideDuration, navSlideDuration
			fade := core.NewMotion(cx, &enter)
			fade.Exit(leave)
			return core.View{
				InertFunc: func() bool { return !cx.Present() },
				Style:     core.Style{Animated: fade.Style()},
				Children:  []core.Node{a.barBackButton(cx, label, back)},
			}
		},
	}
	// Overlays and dialogs stack in the order they appear. This one stays, so
	// a dialog covers the button even when the strip comes after the dialog.
	return core.Overlay{
		PointerEvents: core.PointerEventsBoxNone,
		StyleFunc: func() core.Style {
			at := a.verticalBar.back.Get()
			return core.Style{Left: core.Pt(at.X), Top: core.Pt(at.Y)}
		},
		Children: []core.Node{button},
	}
}

func (a *App) floatingNavigationStyle(cx *core.Scope, st core.Style) core.Style {
	if !a.useNavigationGlass(cx) {
		return st
	}
	st.GlassEffect, st.GlassInteractive = core.GlassRegular, true
	st.Background = core.Transparent
	// Keep the border's layout space so switching material doesn't resize pills.
	st.BorderColor = core.Transparent
	st.Shadows, st.Hover, st.Active = nil, nil, nil
	st.Color = a.roles().Text
	return st
}

// barBackButton is the round button itself, laid out by its parent. It looks
// and answers a press as the one in system apps does.
func (a *App) barBackButton(cx *core.Scope, label func() string, back func()) core.Node {
	held := core.NewSignal(cx, false)
	return core.View{
		TestID:      "vertical-bar-back",
		LabelFunc:   label,
		Tooltip:     a.tooltipFunc(label),
		OnPress:     func(core.PressEvent) { back() },
		OnPressDown: func(core.PressEvent) { held.Set(true) },
		OnPressUp:   func(core.PressEvent) { held.Set(false) },
		StyleFunc: func() core.Style {
			return a.floatingNavigationStyle(cx, core.Style{
				Width:          core.Pt(barBackSize),
				Height:         core.Pt(barBackSize),
				CornerRadius:   barBackSize / 2,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Background:     a.roles().Popover,
			})
		},
		Children: []core.Node{
			core.Icon{
				Symbol: &core.Symbol{Name: "chevron.backward", Weight: core.FontWeightSemibold, Scale: core.SymbolScaleLarge},
				SVG:    lucide.ChevronLeft(),
				StyleFunc: func() core.Style {
					st := core.Style{
						// The system's does not grow with the text size.
						FontSize: 17 / core.Points(cx.Env().FontScale()),
						Color:    core.RGB(0x000000),
						// A touch on the chevron is for the glass to answer.
						PointerEvents: core.PointerEventsNone,
						Transition: core.Transition{
							Duration:   300 * time.Millisecond,
							Easing:     core.Curve{X1: 0.34, Y1: 1.56, X2: 0.64, Y2: 1},
							Properties: core.TransitionTransform | core.TransitionOpacity,
						},
					}
					if a.isDark() {
						st.Color = core.RGB(0xffffff)
					}
					if held.Get() {
						// The glass swells by itself, but not what lies on it.
						st.Transform.Scale, st.Opacity = 1.33, core.Alpha(0.6)
					}
					return st
				},
			},
		},
	}
}

// workspacePage is a page of the workspace that another one precedes.
type workspacePage uint8

const (
	workspaceRoot workspacePage = iota
	workspaceChat
	workspaceThread
	workspaceInvite
)

// pageInFront returns the page a back button in the workspace leaves.
func (a *App) pageInFront() workspacePage {
	if !a.workspaceShown() || a.addingAccount.Get() {
		return workspaceRoot
	}
	single := a.isSinglePane()
	if single && a.activePane.Get() != paneChat {
		return workspaceRoot
	}
	switch {
	case a.selectedInvite.Get() != "":
		// Beside the room list, an invite covers the open room, if any.
		if single || a.selectedRoom.Get() != "" {
			return workspaceInvite
		}
	case a.threadPageOpen():
		return workspaceThread
	case single && !a.hasSelectedMessages():
		return workspaceChat
	}
	return workspaceRoot
}

// workspaceBarBack is the workspace's back button in the strip, which does
// what the arrows in the headers of its pages do elsewhere.
func (a *App) workspaceBarBack(cx *core.Scope) core.Node {
	page := core.NewMemo(cx, a.pageInFront)
	return a.barBack(
		func() bool { return page.Get() != workspaceRoot },
		func() string {
			switch page.Get() {
			case workspaceThread:
				return locales.ThreadBack(cx)
			case workspaceChat, workspaceInvite:
				if a.isSinglePane() {
					return locales.ChatBackToRooms(cx)
				}
			}
			return locales.CommonBack(cx)
		},
		func() {
			switch page.GetUntracked() {
			case workspaceThread:
				a.closeThread()
			case workspaceInvite:
				a.closeInvitePreview()
			case workspaceChat:
				if !a.leaveChat() {
					// The room was left while the list was beside it.
					a.activePane.Set(paneRooms)
				}
			}
		},
	)
}
