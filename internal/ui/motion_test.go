// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestMotionPresetsDirectionAndRestraint(t *testing.T) {
	menuAbove := menuEnterStyle(motionFromAbove)
	menuBelow := menuEnterStyle(motionFromBelow)
	menuExit := menuExitStyle()

	if menuAbove.Transform.TranslateY >= 0 || menuBelow.Transform.TranslateY <= 0 {
		t.Fatalf("menu enter translateY = (%v, %v), want negative from above and positive from below",
			menuAbove.Transform.TranslateY, menuBelow.Transform.TranslateY)
	}
	if menuExit.Transform.Scale <= menuAbove.Transform.Scale || menuExit.Transform.Scale >= 1 {
		t.Fatalf("menu exit scale = %v, want strictly between enter (%v) and 1",
			menuExit.Transform.Scale, menuAbove.Transform.Scale)
	}
	if menuExit.Transform.TranslateY != 0 {
		t.Fatalf("menu exit translateY = %v, want 0", menuExit.Transform.TranslateY)
	}

	popAbove := popoverEnterStyle(motionFromAbove)
	popBelow := popoverEnterStyle(motionFromBelow)
	popExit := popoverExitStyle()

	if popAbove.Transform.TranslateY >= 0 || popBelow.Transform.TranslateY <= 0 {
		t.Fatalf("popover enter translateY = (%v, %v), want negative from above and positive from below",
			popAbove.Transform.TranslateY, popBelow.Transform.TranslateY)
	}
	if popExit.Transform.Scale <= popAbove.Transform.Scale || popExit.Transform.Scale >= 1 {
		t.Fatalf("popover exit scale = %v, want strictly between enter (%v) and 1",
			popExit.Transform.Scale, popAbove.Transform.Scale)
	}
}

func TestMotionTransitionsExplicitProperties(t *testing.T) {
	cases := []struct {
		name string
		tr   core.Transition
		want core.TransitionProperty
	}{
		{"bg", motionTransitionBg(), core.TransitionBackground},
		{"bg-opacity", motionTransitionBgOpacity(), core.TransitionBackground | core.TransitionOpacity},
		{"swipe-indicator", motionTransitionSwipeIndicator(), core.TransitionBackground | core.TransitionTransform},
		{"popover", motionTransitionPopover(), core.TransitionOpacity | core.TransitionTransform},
		{"suggest", motionTransitionSuggest(), core.TransitionOpacity | core.TransitionTransform},
		{"data-bar", motionTransitionDataBar(), core.TransitionLayout | core.TransitionBackground},
		{"floating-pill", motionTransitionFloatingPill(), core.TransitionBackground | core.TransitionBorder},
	}
	for _, tc := range cases {
		if tc.tr.Duration <= 0 {
			t.Errorf("%s: Duration = %v, want > 0", tc.name, tc.tr.Duration)
		}
		if tc.tr.Properties != tc.want {
			t.Errorf("%s: Properties = %v, want %v", tc.name, tc.tr.Properties, tc.want)
		}
	}
}

func TestMountedMotionSpecsAndMidExitReentry(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec mountedMotionSpec
	}{
		{"toast", toastMountedMotion()},
		{"floating-pill", floatingPillMountedMotion()},
		{"typing-strip", typingStripMountedMotion()},
	} {
		if tc.spec.enterDur <= 0 || tc.spec.exitDur <= 0 {
			t.Errorf("%s: durations = (%v, %v), want > 0", tc.name, tc.spec.enterDur, tc.spec.exitDur)
		}
		if tc.spec.exitDur > tc.spec.enterDur {
			t.Errorf("%s: exit duration %v exceeds enter duration %v", tc.name, tc.spec.exitDur, tc.spec.enterDur)
		}
	}
	if got := typingStripMountedMotion().enterY; got != 0 {
		t.Fatalf("typing strip enterY = %v, want 0 so bottom edge stays flush with composer", got)
	}

	var show *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		show = core.NewSignal(cx, false)
		m := newMountedMotion(cx, show.Get, floatingPillMountedMotion())
		return core.Show{
			When: m.mounted.Get,
			Then: func(*core.Scope) core.Node {
				return core.View{TestID: "slot", Style: core.Style{Width: core.Pt(40), Height: core.Pt(20), Animated: m.style}}
			},
		}
	}, nsgotest.Size(300, 200))

	app.Post(func() { show.Set(true) })
	app.Advance(motionQuick)
	if got := len(app.Query("id:slot")); got != 1 {
		t.Fatalf("mounted slots = %d, want 1", got)
	}

	// Hide and immediately re-show mid-exit: must reuse the single slot and
	// stay mounted after the original exit duration elapses.
	app.Post(func() { show.Set(false) })
	app.Advance(motionPopover / 2)
	app.Post(func() { show.Set(true) })
	app.Advance(motionPopover + motionQuick)
	if got := len(app.Query("id:slot")); got != 1 {
		t.Fatalf("mounted slots after mid-exit re-entry = %d, want 1", got)
	}

	// Hiding cleanly unmounts once exitDur completes.
	app.Post(func() { show.Set(false) })
	app.Advance(motionPopover + 20*time.Millisecond)
	if got := len(app.Query("id:slot")); got != 0 {
		t.Fatalf("mounted slots after exit = %d, want 0", got)
	}
}

func TestMobileSelectionHapticsForSwitchAndReaction(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var toggled bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		checked := core.NewSignal(cx, false)
		return a.adwSwitch(cx, func() string { return "Demo toggle" }, checked.Get, nil, func(v bool) {
			toggled = v
			checked.Set(v)
		})
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSAndroid, Locale: "en-US"}))

	app.Press("label:Demo toggle")
	app.Advance(0)
	if !toggled {
		t.Fatal("expected adwSwitch toggle to fire onChange")
	}
	app.Post(func() {
		a.toggleMessageReaction(&state.Message{RoomID: "!r:example.org", EventID: "$e1"}, "👍")
	})
	app.Advance(0)

	want := []core.Haptic{core.HapticSelection, core.HapticSelection}
	if !slices.Equal(app.Haptics, want) {
		t.Fatalf("haptics = %v, want %v", app.Haptics, want)
	}
}
