// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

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

func TestMotionLayoutAndSpringPresets(t *testing.T) {
	zoom := motionZoomSpring()
	if zoom.Mass <= 0 || zoom.Stiffness <= 0 || zoom.Damping <= 0 {
		t.Fatalf("invalid zoom spring: %+v", zoom)
	}
	zeta := zoom.Damping / (2 * math.Sqrt(zoom.Stiffness*zoom.Mass))
	if zeta < 0.92 || zeta > 1.05 {
		t.Fatalf("zoom spring damping ratio = %.3f, want near-critically damped [0.92, 1.05]", zeta)
	}

	pane := motionPaneLayoutAnim()
	if pane.Update == nil || pane.Update.Curve != core.LayoutSpring || pane.Update.Duration != motionPane || pane.Update.DampingRatio != 1 {
		t.Fatalf("pane layout anim = %+v, want critically damped LayoutSpring(%v)", pane.Update, motionPane)
	}
	if pane.Create != nil || pane.Delete != nil {
		t.Fatalf("pane layout anim should set Update only, got Create=%v Delete=%v", pane.Create, pane.Delete)
	}

	ind := motionIndicatorLayoutAnim()
	if ind.Update == nil || ind.Update.Curve != core.LayoutSpring || ind.Update.DampingRatio < 0.92 || ind.Update.DampingRatio > 1 {
		t.Fatalf("indicator layout anim = %+v, want near-critically damped LayoutSpring", ind.Update)
	}

	surf := motionSurfaceLayoutAnim()
	if surf.Create == nil || surf.Update == nil || surf.Delete == nil {
		t.Fatalf("surface layout anim missing phase: %+v", surf)
	}
	if surf.Update.Curve != core.LayoutSpring {
		t.Fatalf("surface Update curve = %v, want LayoutSpring", surf.Update.Curve)
	}
	if surf.Delete.Duration > surf.Create.Duration {
		t.Fatalf("surface Delete duration %v exceeds Create %v", surf.Delete.Duration, surf.Create.Duration)
	}

	if a, b := nextMotionMatchID("test"), nextMotionMatchID("test"); a == b {
		t.Fatalf("nextMotionMatchID returned duplicate %q", a)
	}
}

func TestRetainedMountHoldsOnCloseCancelsOnReopenAndRespectsReducedMotion(t *testing.T) {
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, true)
		mounted := newRetainedMount(cx, open.Get, motionPane)
		return core.Show{
			When: mounted.Get,
			Then: func(*core.Scope) core.Node {
				return core.View{TestID: "retained", Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}}
			},
		}
	}, nsgotest.Size(200, 200))

	if len(app.QueryMounted("id:retained")) != 1 {
		t.Fatal("expected retained view to start mounted")
	}

	// Closing holds content during the close transition, then unmounts.
	app.Post(func() { open.Set(false) })
	app.Advance(motionPane / 2)
	if len(app.QueryMounted("id:retained")) != 1 {
		t.Fatal("expected retained view to stay mounted mid-close")
	}

	// Re-opening mid-close cancels the pending unmount.
	app.Post(func() { open.Set(true) })
	app.Advance(motionPane + 20*time.Millisecond)
	if len(app.QueryMounted("id:retained")) != 1 {
		t.Fatal("re-opening mid-close must cancel pending unmount")
	}

	// Closing to completion unmounts cleanly.
	app.Post(func() { open.Set(false) })
	app.Advance(motionPane + 20*time.Millisecond)
	if len(app.QueryMounted("id:retained")) != 0 {
		t.Fatal("expected retained view to unmount after hold duration")
	}

	// Under ReduceMotion, closing unmounts immediately.
	var openRM *core.Signal[bool]
	appRM := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		openRM = core.NewSignal(cx, true)
		mounted := newRetainedMount(cx, openRM.Get, motionPane)
		return core.Show{
			When: mounted.Get,
			Then: func(*core.Scope) core.Node {
				return core.View{TestID: "retained-rm", Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}}
			},
		}
	}, nsgotest.Size(200, 200), nsgotest.Environment(core.Environment{OS: core.OSLinux, Locale: "en-US", ReduceMotion: true}))

	appRM.Post(func() { openRM.Set(false) })
	appRM.Advance(0)
	if len(appRM.QueryMounted("id:retained-rm")) != 0 {
		t.Fatal("expected ReduceMotion to unmount retained view immediately")
	}
}

func TestRightSidebarRetainsContentAndAnimatesConversationOnClose(t *testing.T) {
	rid := id.RoomID("!sidebar-motion:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 760), nsgotest.ManualFrames())
	app.Advance(time.Second)

	app.Post(func() { a.rightPane.Set("members") })
	app.Advance(time.Second)
	openTimelineW := app.Find("id:chat-timeline-scroll").ShownFrame.Size.Width

	app.Post(func() { a.rightPane.Set("") })
	app.Advance(motionPane / 2)
	if len(app.QueryMounted("id:right-sidebar")) != 1 {
		t.Fatal("expected right-sidebar content to stay mounted mid-close")
	}
	midTimeline := app.Find("id:chat-timeline-scroll")
	if midTimeline.ShownFrame.Size.Width <= openTimelineW || midTimeline.ShownFrame.Size.Width >= midTimeline.Frame.Size.Width {
		t.Fatalf("conversation width did not animate mid-close: open=%v mid=%v final=%v",
			openTimelineW, midTimeline.ShownFrame.Size.Width, midTimeline.Frame.Size.Width)
	}

	app.Advance(motionPane)
	if len(app.QueryMounted("id:right-sidebar")) != 0 {
		t.Fatal("expected right-sidebar to unmount after close transition")
	}
}

func TestUserDeckRetainsContentAndAnimatesUserBar(t *testing.T) {
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(380, 800), nsgotest.ManualFrames())
	app.Advance(time.Second)

	app.Press("id:account-switcher-trigger")
	app.Advance(time.Second)
	if len(app.QueryMounted("id:user-hub-quick-actions")) != 1 {
		t.Fatal("expected user deck content to be mounted when open")
	}
	openBarY := app.Find("id:user-bar").ShownFrame.Origin.Y

	app.Press("id:user-deck-scrim")
	app.Advance(motionPane / 2)
	if len(app.QueryMounted("id:user-hub-quick-actions")) != 1 {
		t.Fatal("expected user deck content to stay mounted mid-close")
	}
	midBar := app.Find("id:user-bar")
	if midBar.ShownFrame.Origin.Y <= openBarY || midBar.ShownFrame.Origin.Y >= midBar.Frame.Origin.Y {
		t.Fatalf("user-bar Y did not animate mid-close: open=%v mid=%v final=%v",
			openBarY, midBar.ShownFrame.Origin.Y, midBar.Frame.Origin.Y)
	}

	app.Advance(motionPane)
	if len(app.QueryMounted("id:user-hub-quick-actions")) != 0 {
		t.Fatal("expected user deck content to unmount after close transition")
	}
}

func TestSpaceRailCollapseAnimatesRoomSidebarAndIndicatorGlides(t *testing.T) {
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Spaces = []state.Space{
			{ID: state.SpaceIDHome, Kind: state.SpaceHome, Name: "Home"},
			{ID: state.SpaceIDDMs, Kind: state.SpaceDMs, Name: "DMs"},
		}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.ManualFrames())
	app.Advance(time.Second)

	app.Find("id:space-rail-active-indicator")
	app.Post(func() { a.selectSpace(state.SpaceIDDMs) })
	app.Advance(40 * time.Millisecond)
	if app.LayoutAnimation == nil || app.LayoutAnimation.Update == nil || app.LayoutAnimation.Update.Curve != core.LayoutSpring {
		t.Fatalf("space switch LayoutAnimation = %+v, want LayoutSpring Update", app.LayoutAnimation)
	}
	app.Advance(time.Second)

	// Return to Home so the rail collapse button is shown.
	app.Post(func() { a.selectSpace(state.SpaceIDHome) })
	app.Advance(time.Second)
	initListW := app.Find("id:room-sidebar-list").ShownFrame.Size.Width

	app.Press("id:sidebar-toggle-rail")
	app.Advance(motionPane / 2)
	midList := app.Find("id:room-sidebar-list")
	if midList.ShownFrame.Size.Width <= initListW || midList.ShownFrame.Size.Width >= midList.Frame.Size.Width {
		t.Fatalf("room-sidebar-list width did not animate mid-collapse: init=%v mid=%v final=%v",
			initListW, midList.ShownFrame.Size.Width, midList.Frame.Size.Width)
	}
}

func TestToggleGroupThumbMatchIDAndMobileHaptic(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		src := core.NewSignal(cx, 0)
		return a.adwToggleGroup(cx,
			adwToggleOption{Label: "First", Active: func() bool { return src.Get() == 0 }, OnPress: func() { src.Set(0) }},
			adwToggleOption{Label: "Second", Active: func() bool { return src.Get() == 1 }, OnPress: func() { src.Set(1) }},
		)
	}, nsgotest.Size(320, 80), nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{OS: core.OSAndroid, Locale: "en-US"}))
	app.Advance(time.Second)

	app.Press("text:Second")
	app.Advance(20 * time.Millisecond)
	if app.LayoutAnimation == nil || app.LayoutAnimation.Update == nil || app.LayoutAnimation.Update.Curve != core.LayoutSpring {
		t.Fatalf("toggle group LayoutAnimation = %+v, want LayoutSpring Update", app.LayoutAnimation)
	}
	wantHaptics := []core.Haptic{core.HapticSelection}
	if !slices.Equal(app.Haptics, wantHaptics) {
		t.Fatalf("haptics = %v, want %v", app.Haptics, wantHaptics)
	}
}

func TestComposerReplyBannerAnimatesLayout(t *testing.T) {
	rid := id.RoomID("!composer-motion:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.ManualFrames())
	app.Advance(time.Second)

	before := app.Find("id:chat-composer").ShownFrame.Size.Height
	app.Post(func() {
		a.composer.replyTo.Set(&state.ReplyRef{EventID: "$m1", Sender: "@alice:example.org"})
	})
	app.Advance(40 * time.Millisecond)
	if app.LayoutAnimation == nil || app.LayoutAnimation.Update == nil || app.LayoutAnimation.Update.Curve != core.LayoutSpring {
		t.Fatalf("composer banner LayoutAnimation = %+v, want LayoutSpring Update", app.LayoutAnimation)
	}
	mid := app.Find("id:chat-composer")
	if mid.ShownFrame.Size.Height <= before || mid.ShownFrame.Size.Height >= mid.Frame.Size.Height {
		t.Fatalf("composer height did not animate mid-open: before=%v mid=%v final=%v",
			before, mid.ShownFrame.Size.Height, mid.Frame.Size.Height)
	}
}
