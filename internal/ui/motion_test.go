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
	"crychic/internal/matrix"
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

func TestFloatingExitsTravelLess(t *testing.T) {
	for _, spec := range []presenceMotionSpec{toastMotion(), floatingPillMotion()} {
		for _, track := range spec.exitSpec().Tracks {
			end := track.Stops[len(track.Stops)-1].Value
			switch track.Channel {
			case core.MotionTranslateY:
				if end < 0 || end >= float64(uiPt(spec.enterY)) {
					t.Errorf("exit offset %v, entrance %v", end, uiPt(spec.enterY))
				}
			case core.MotionScale:
				if end <= spec.enterScale || end > 1 {
					t.Errorf("exit scale %v, entrance %v", end, spec.enterScale)
				}
			}
		}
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
		{"popover", motionTransitionPopover(), core.TransitionOpacity | core.TransitionTransform},
		{"suggest", motionTransitionSuggest(), core.TransitionOpacity | core.TransitionTransform},
		{"media-controls", motionTransitionMedia(core.TransitionOpacity | core.TransitionTransform), core.TransitionOpacity | core.TransitionTransform},
		{"media-subtitles", motionTransitionMedia(core.TransitionLayout), core.TransitionLayout},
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

func TestAnimatedPresenceReversesInPlace(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec presenceMotionSpec
		want presenceMotionSpec
	}{
		{"toast", toastMotion(), presenceMotionSpec{enterDur: motionNormal, exitDur: motionQuick, enterY: 8, enterScale: 0.96}},
		{"floating-pill", floatingPillMotion(), presenceMotionSpec{enterDur: motionQuick, exitDur: motionPopover, enterY: 6, enterScale: 0.94}},
		{"typing-strip", typingStripMotion(), presenceMotionSpec{enterDur: motionQuick, exitDur: motionPopover}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.spec != tc.want {
				t.Fatalf("motion = %+v, want %+v", tc.spec, tc.want)
			}
			var show *core.Signal[bool]
			var progressID uint32
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				show = core.NewSignal(cx, true)
				return animatedPresence(cx, show.Get, tc.spec, func(cx *core.Scope, animated *core.AnimatedStyle) core.Node {
					progressID = animated.Opacity.AnimatedNodeID()
					return core.View{
						TestID:    "slot",
						InertFunc: func() bool { return !cx.Present() },
						Style:     core.Style{Width: core.Pt(40), Height: core.Pt(20), Animated: animated},
					}
				})
			}, nsgotest.Size(300, 200), nsgotest.ManualFrames())
			setShown := func(shown bool) {
				app.Post(func() { show.Set(shown) })
				app.Advance(0)
			}
			progress := func() float64 { return app.AnimatedValue(progressID) }
			initialID := app.FindMounted("id:slot").ID
			if got := progress(); got != 1 {
				t.Fatalf("initially visible progress = %v, want 1", got)
			}

			setShown(false)
			if !app.FindMounted("id:slot").Props.Disabled {
				t.Fatal("slot took input on the first exit frame")
			}
			app.Advance(tc.spec.exitDur / 2)
			mid := progress()
			if mid <= 0 || mid >= 1 {
				t.Fatalf("mid-exit progress = %v", mid)
			}
			setShown(true)
			if slot := app.FindMounted("id:slot"); slot.ID != initialID || slot.Props.Disabled {
				t.Fatalf("return replaced or disabled the slot: id=%v, disabled=%v", slot.ID, slot.Props.Disabled)
			}
			if got := progress(); math.Abs(got-mid) > 0.001 {
				t.Fatalf("return jumped from %v to %v", mid, got)
			}
			app.Advance(tc.spec.enterDur / 2)
			if got := progress(); got <= mid || got >= 1 {
				t.Fatalf("return progress = %v, want between %v and 1", got, mid)
			}
			app.Advance(tc.spec.enterDur)
			if got := progress(); got != 1 || app.FindMounted("id:slot").ID != initialID {
				t.Fatalf("slot did not survive its old exit at full opacity: %v", got)
			}

			setShown(false)
			app.Advance(tc.spec.exitDur + 20*time.Millisecond)
			if len(app.QueryMounted("id:slot")) != 0 {
				t.Fatal("slot remained mounted after exit")
			}
			setShown(true)
			if got := progress(); got != 0 {
				t.Fatalf("new entrance started at %v, want 0", got)
			}
			app.Advance(tc.spec.enterDur / 2)
			if got := progress(); got <= 0.5 || got >= 1 {
				t.Fatalf("expected a fast start, mid-entrance progress = %v", got)
			}
		})
	}
}

func TestAnimatedPresenceInstant(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spec   presenceMotionSpec
		reduce bool
	}{
		{"reduced-motion", toastMotion(), true},
		{"zero-duration", presenceMotionSpec{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var show *core.Signal[bool]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				show = core.NewSignal(cx, false)
				return animatedPresence(cx, show.Get, tc.spec, func(_ *core.Scope, animated *core.AnimatedStyle) core.Node {
					return core.View{TestID: "slot", Style: core.Style{Width: core.Pt(40), Height: core.Pt(20), Animated: animated}}
				})
			}, nsgotest.Size(300, 200), nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{ReduceMotion: tc.reduce}))
			app.Post(func() { show.Set(true) })
			app.Advance(0)
			if got := app.Animated("id:slot").Opacity; got != 1 {
				t.Fatalf("instant entrance opacity = %v, want 1", got)
			}
			app.Post(func() { show.Set(false) })
			app.Advance(0)
			if len(app.QueryMounted("id:slot")) != 0 {
				t.Fatal("instant exit left the slot mounted")
			}
		})
	}
}

func TestToastRetainsInertActionUntilReturn(t *testing.T) {
	a, app := startFeedbackApp(t)
	limit := matrix.UserLimit{InfoURI: "https://example.org/quota", CanUpgrade: true}
	a.toastWithLimit("Limit reached", limit)
	app.Advance(motionNormal + 20*time.Millisecond)
	app.Find("text:Upgrade")

	app.Post(func() {
		a.toastText.Set("")
		a.toastLimit.Set(matrix.UserLimit{})
	})
	app.Advance(motionQuick / 2)
	app.FindMounted("text:Limit reached")
	if !app.FindMounted("text:Upgrade").Props.Disabled {
		t.Fatal("toast action still active during exit")
	}

	a.toastWithLimit("Try again", limit)
	app.Advance(0)
	app.FindMounted("text:Try again")
	if app.FindMounted("text:Upgrade").Props.Disabled {
		t.Fatal("toast action still inert after return")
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
	swipe := motionSwipeSpring()
	if ratio := swipe.Damping / (2 * math.Sqrt(swipe.Stiffness*swipe.Mass)); ratio < 0.92 || ratio > 1 {
		t.Fatalf("swipe damping ratio = %v", ratio)
	}
	if sheet := dockedSheetSpring().Update; sheet == nil || sheet.DampingRatio < 0.92 || sheet.DampingRatio > 1 {
		t.Fatalf("docked sheet spring = %+v", sheet)
	}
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

func TestRetainedPresenceCancelsPendingExit(t *testing.T) {
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, true)
		return retainedPresence(open.Get, pictureFadeDuration, func(*core.Scope) core.Node {
			return core.View{TestID: "retained", Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}}
		})
	}, nsgotest.Size(200, 200), nsgotest.ManualFrames())
	setOpen := func(value bool) {
		app.Post(func() { open.Set(value) })
		app.Advance(0)
	}
	initialID := app.FindMounted("id:retained").ID
	setOpen(false)
	app.Advance(pictureFadeDuration / 2)
	if app.FindMounted("id:retained").ID != initialID {
		t.Fatal("closing replaced the retained view")
	}
	setOpen(true)
	app.Advance(pictureFadeDuration)
	if app.FindMounted("id:retained").ID != initialID {
		t.Fatal("reopening lost the retained view")
	}
	setOpen(false)
	app.Advance(pictureFadeDuration)
	if len(app.QueryMounted("id:retained")) != 0 {
		t.Fatal("retained view remained mounted after the hold")
	}
	app.SetEnvironment(core.Environment{OS: core.OSLinux, Locale: "en-US", ReduceMotion: true})
	setOpen(true)
	app.FindMounted("id:retained")
	setOpen(false)
	if len(app.QueryMounted("id:retained")) != 0 {
		t.Fatal("reduced motion did not unmount the retained view immediately")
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
	if !app.FindMounted("id:right-sidebar").Props.Disabled {
		t.Fatal("right-sidebar content must be inert while closing")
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
	list := app.Find("id:room-sidebar-list")
	beforeWidth := list.Frame.Size.Width
	app.Post(func() {
		a.selectSpace(state.SpaceIDDMs)
		a.leftRoomWidth.Set(defaultLeftRoomWidth + 40)
	})
	app.Advance(40 * time.Millisecond)
	if app.LayoutAnimation == nil || app.LayoutAnimation.Update == nil || app.LayoutAnimation.Update.Curve != core.LayoutSpring {
		t.Fatalf("space switch LayoutAnimation = %+v, want LayoutSpring Update", app.LayoutAnimation)
	}
	indicator := app.Find("id:space-rail-active-indicator")
	if indicator.ShownFrame.Origin.Y >= indicator.Frame.Origin.Y {
		t.Fatalf("rail indicator did not glide down: shown=%v frame=%v", indicator.ShownFrame, indicator.Frame)
	}
	if list.Frame.Size.Width == beforeWidth || list.ShownFrame != list.Frame {
		t.Fatalf("room list did not snap: before=%v shown=%v frame=%v", beforeWidth, list.ShownFrame, list.Frame)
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

func TestPaneToggleAnimationsStayInTheirPane(t *testing.T) {
	const timeline, roomList = "id:chat-timeline-scroll", "id:room-sidebar-list"
	for _, tc := range []struct {
		name     string
		toggle   func(*App)
		animated string
		still    string
	}{
		// Each toggle also resizes the other pane, which must snap.
		{"right sidebar", func(a *App) {
			a.rightPane.Set("")
			a.leftRoomWidth.Set(defaultLeftRoomWidth + 40)
		}, timeline, roomList},
		{"space rail", func(a *App) {
			a.toggleSpaceRailCollapsed()
			a.rightSidebarWidth.Set(defaultRightSidebarW + 40)
		}, roomList, timeline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rid := id.RoomID("!pane-scope:example.org")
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
			animatedW := app.Find(tc.animated).Frame.Size.Width
			stillW := app.Find(tc.still).Frame.Size.Width

			app.Post(func() { tc.toggle(a) })
			app.Advance(motionPane / 2)

			animated := app.Find(tc.animated)
			if shown := animated.ShownFrame.Size.Width; shown <= animatedW || shown >= animated.Frame.Size.Width {
				t.Fatalf("%s width did not animate: before=%v shown=%v final=%v", tc.animated, animatedW, shown, animated.Frame.Size.Width)
			}
			still := app.Find(tc.still)
			if still.Frame.Size.Width == stillW {
				t.Fatalf("%s width did not change: %v", tc.still, stillW)
			}
			if still.ShownFrame != still.Frame {
				t.Fatalf("animation leaked to %s: shown=%v frame=%v", tc.still, still.ShownFrame, still.Frame)
			}
		})
	}
}

func TestToggleGroupThumbMatchIDAndMobileHaptic(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		src := core.NewSignal(cx, 0)
		return core.Group{
			a.adwToggleGroup(cx,
				adwToggleOption{Label: "First", Active: func() bool { return src.Get() == 0 }, OnPress: func() { src.Set(0) }},
				adwToggleOption{Label: "Second", Active: func() bool { return src.Get() == 1 }, OnPress: func() { src.Set(1) }},
			),
			core.View{TestID: "sibling", StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(core.Points(40 + 40*src.Get())), Height: core.Pt(8)}
			}},
		}
	}, nsgotest.Size(320, 80), nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{OS: core.OSAndroid, Locale: "en-US"}))
	app.Advance(time.Second)

	app.Press("text:Second")
	app.Advance(20 * time.Millisecond)
	if app.LayoutAnimation == nil || app.LayoutAnimation.Update == nil || app.LayoutAnimation.Update.Curve != core.LayoutSpring {
		t.Fatalf("toggle group LayoutAnimation = %+v, want LayoutSpring Update", app.LayoutAnimation)
	}
	thumb := app.Find("role:radio Second").Children[0]
	if thumb.ShownFrame.Origin.X >= thumb.Frame.Origin.X {
		t.Fatalf("toggle thumb did not glide right: shown=%v frame=%v", thumb.ShownFrame, thumb.Frame)
	}
	sibling := app.Find("id:sibling")
	if sibling.Frame.Size.Width != 80 || sibling.ShownFrame != sibling.Frame {
		t.Fatalf("toggle sibling did not snap: shown=%v frame=%v", sibling.ShownFrame, sibling.Frame)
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
	mid := app.Find("id:chat-composer")
	if mid.ShownFrame.Size.Height <= before || mid.ShownFrame.Size.Height >= mid.Frame.Size.Height {
		t.Fatalf("composer height did not animate mid-open: before=%v mid=%v final=%v",
			before, mid.ShownFrame.Size.Height, mid.Frame.Size.Height)
	}
}
