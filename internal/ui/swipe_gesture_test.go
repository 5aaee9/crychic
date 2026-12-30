// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestHorizontalSwipeBidirectional(t *testing.T) {
	var leftCommits, rightCommits, begins int
	var swipe *horizontalSwipe

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		swipe = newHorizontalSwipe(cx, horizontalSwipeConfig{
			CanSwipeLeft:  func() bool { return true },
			CanSwipeRight: func() bool { return true },
			OnBegin:       func() { begins++ },
			OnCommitLeft:  func() { leftCommits++ },
			OnCommitRight: func() { rightCommits++ },
		})
		row := core.View{
			TestID: "swipe-row",
			Style:  core.Style{Width: core.Pt(300), Height: core.Pt(48)},
			Children: []core.Node{
				core.View{
					TestID: "swipe-content",
					Style: core.Style{
						Width:    core.Pt(300),
						Height:   core.Pt(48),
						Animated: &core.AnimatedStyle{TranslateX: swipe.TranslateX},
					},
				},
			},
		}
		swipe.Apply(&row)
		return row
	}, nsgotest.Size(320, 120), nsgotest.Environment(core.Environment{
		OS:      core.OSLinux,
		Idiom:   core.IdiomDesktop,
		Pointer: core.PointerFine,
	}))
	app.Advance(0)

	// Touch swipe right follows finger 1:1 and commits right action.
	f := app.Touch("id:swipe-row", core.Point{X: 100, Y: 24})
	f.Move(core.Point{X: 110, Y: 24}) // +10pt slop -> 0pt visual
	f.Move(core.Point{X: 135, Y: 24}) // +35pt total -> +25pt visual
	app.Advance(0)
	if got := app.Find("id:swipe-content").Animated.TranslateX; got != 25 {
		t.Fatalf("right mid-swipe TranslateX = %v, want 25", got)
	}
	if got := swipe.Direction.Get(); got != swipeDirRight {
		t.Fatalf("Direction = %v, want swipeDirRight", got)
	}
	f.Move(core.Point{X: 160, Y: 24}) // +60pt total -> +50pt visual (past 44pt threshold)
	app.Advance(0)
	if !swipe.Armed.Get() {
		t.Fatal("expected swipe armed past right threshold")
	}
	f.Lift()
	app.Advance(0)
	if rightCommits != 1 || leftCommits != 0 {
		t.Fatalf("commits after right touch swipe = (left=%d, right=%d), want (0, 1)", leftCommits, rightCommits)
	}

	// Touchpad swipe left commits left action.
	app.TouchpadScroll("id:swipe-row", core.Point{}, core.Point{X: -30}, core.Point{X: -30})
	app.Advance(0)
	if leftCommits != 1 || rightCommits != 1 {
		t.Fatalf("commits after left touchpad swipe = (left=%d, right=%d), want (1, 1)", leftCommits, rightCommits)
	}

	// Cancelled touch swipe does not commit.
	f = app.Touch("id:swipe-row", core.Point{X: 200, Y: 24})
	f.Move(core.Point{X: 190, Y: 24})
	f.Move(core.Point{X: 140, Y: 24})
	app.Advance(0)
	if !swipe.Armed.Get() {
		t.Fatal("expected swipe armed before cancel")
	}
	swipe.OnPan(core.PanEvent{Phase: core.GestureCancelled, Pointer: core.PointerTouch})
	app.Advance(0)
	if leftCommits != 1 || rightCommits != 1 {
		t.Fatalf("commits after cancel = (left=%d, right=%d), want (1, 1)", leftCommits, rightCommits)
	}
	if swipe.Direction.Get() != swipeDirNone || swipe.Armed.Get() {
		t.Fatal("cancel left swipe armed or directional")
	}
	app.Advance(time.Second)
	if swipe.Revealed.Get() {
		t.Fatal("swipe stayed revealed after settling")
	}
	if begins != 3 {
		t.Fatalf("OnBegin count = %d, want 3", begins)
	}
}
