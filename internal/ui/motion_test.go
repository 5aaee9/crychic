// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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
