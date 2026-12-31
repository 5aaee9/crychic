// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMacWorkspaceTitleBar(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulates the window manager's title bar insets")
	}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US", ReduceMotion: true}
	a, app, _ := newComposerMotionTestApp(t, env)
	checkBar := func(style core.TitleBarStyle, height core.Points) {
		t.Helper()
		for i := len(app.Window) - 1; i >= 0; i-- {
			if req := app.Window[i]; req.Action == nsgotest.WindowSetTitleBar {
				if req.TitleBar != style || req.Height != height {
					t.Fatalf("title bar = %v/%v, want %v/%v", req.TitleBar, req.Height, style, height)
				}
				return
			}
		}
		t.Fatal("missing title bar request")
	}
	checkBar(core.TitleBarHidden, headerBarHeight)
	checkRail := func(left core.Points) {
		const want = spaceRailWidth
		t.Helper()
		env.TitleBar = core.Edges{}
		if left > 0 {
			env.TitleBar = core.Edges{Top: headerBarHeight, Left: left}
		}
		app.SetEnvironment(env)
		app.Advance(time.Second)
		rail := app.Find("id:space-rail-container").WindowFrame()
		list := app.Find("id:room-sidebar-list").WindowFrame()
		if rail.Size.Width != want || list.Origin.X != want {
			t.Fatalf("title inset %v: rail width %v, room list starts at %v, want %v", left, rail.Size.Width, list.Origin.X, want)
		}
		home := app.Find("label:Home").WindowFrame()
		if center := home.Origin.X + home.Size.Width/2; center < want/2-1 || center > want/2+1 || home.Origin.Y < env.TitleBar.Top {
			t.Fatalf("Home at %+v, want centered below window controls in %vpt rail", home, want)
		}
		if x := app.Find("id:space-rail-active-indicator").WindowFrame().Origin.X; x > 1 {
			t.Fatalf("active indicator inset %v, want it against the left edge", x)
		}
	}
	checkRail(84) // Initial AppKit inset before applying the smaller buttons.
	checkRail(0)
	checkRail(62)
	checkToggle := func() {
		t.Helper()
		if pos := app.Find("id:sidebar-toggle-rail").WindowFrame().Origin; pos.X < env.TitleBar.Left && pos.Y < env.TitleBar.Top {
			t.Fatalf("sidebar toggle at %v overlaps window controls", pos)
		}
	}
	checkToggle()
	chatX := app.Find("id:chat-timeline-scroll").WindowFrame().Origin.X
	a.toggleSpaceRailCollapsed()
	app.Advance(time.Second)
	checkToggle()
	if x := app.Find("id:chat-timeline-scroll").WindowFrame().Origin.X; x != chatX {
		t.Fatalf("collapsing the rail moved chat from %v to %v", chatX, x)
	}
	a.leftRoomWidth.Set(minLeftRoomWidth)
	app.Advance(time.Second)
	checkToggle()
	app.Resize(480, 600)
	app.Advance(time.Second)
	checkBar(core.TitleBarDefault, 0)
}

func TestMacTrafficLightsFollowRailScale(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulates macOS window commands")
	}
	resetUIScale(t)
	a, app, _ := newComposerMotionTestApp(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US", ReduceMotion: true})
	check := func(want core.WindowControls) {
		t.Helper()
		app.Advance(time.Second)
		for i := len(app.Window) - 1; i >= 0; i-- {
			if req := app.Window[i]; req.Action == nsgotest.WindowSetControls {
				if req.Controls != want {
					t.Fatalf("window controls = %+v, want %+v", req.Controls, want)
				}
				return
			}
		}
		t.Fatal("missing window controls request")
	}
	app.Resize(1440, 900)
	for _, tc := range []struct {
		percent   int
		left, gap core.Points
	}{{100, 6, 6}, {80, 3, 3}, {150, 21, 6}} {
		a.setInterfaceScale(tc.percent)
		check(core.WindowControls{TrafficLights: core.Point{X: tc.left}, TrafficLightSize: 12, TrafficLightGap: tc.gap})
		width := app.Find("id:space-rail-container").Frame.Size.Width
		if width != 2*tc.left+3*12+2*tc.gap {
			t.Fatalf("at %d%%, traffic lights off center in %vpt rail", tc.percent, width)
		}
	}
	app.Resize(480, 600)
	check(core.WindowControls{})
	app.Resize(1440, 900)
	check(core.WindowControls{TrafficLights: core.Point{X: 21}, TrafficLightSize: 12, TrafficLightGap: 6})
}

func TestMacSpaceRailReservesChatWidth(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulates the window manager's title bar insets")
	}
	resetUIScale(t)
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US", ReduceMotion: true}
	a, app, _ := newComposerMotionTestApp(t, env)
	a.setInterfaceScale(80)
	app.Advance(time.Second)
	env.TitleBar = core.Edges{Left: 84, Top: uiPt(headerBarHeight)}
	app.SetEnvironment(env)
	a.leftRoomWidth.Set(maxLeftRoomWidth)
	a.rightSidebarWidth.Set(maxRightSidebarW)
	a.rightPane.Set("members")
	for _, width := range []core.Points{narrowLayoutMaxWidth, halfLayoutMaxWidth} {
		app.Resize(uiPt(width), 600)
		app.Advance(time.Second)
		if got := app.Exists("id:right-sidebar"); got != (width == halfLayoutMaxWidth) {
			t.Fatalf("at width %v right sidebar visible = %v", uiPt(width), got)
		}
		if got := app.Find("id:space-rail-container").Frame.Size.Width; got != 48 {
			t.Fatalf("at 80%% scale the rail is %vpt, want 48pt", got)
		}
		if got := app.Find("id:chat-timeline-scroll").Frame.Size.Width; got < uiPt(minChatPaneWidth) {
			t.Fatalf("at width %v chat shrank to %v, want at least %v", uiPt(width), got, uiPt(minChatPaneWidth))
		}
	}
}

func TestIsMobilePlatform(t *testing.T) {
	if isMobilePlatform(nil) {
		t.Error("no scope counts as mobile")
	}
	for os, want := range map[core.OS]bool{
		core.OSAndroid: true,
		core.OSIOS:     true,
		core.OSLinux:   false,
		core.OSMacOS:   false,
		core.OSWindows: false,
	} {
		var got bool
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			got = isMobilePlatform(cx)
			return core.View{}
		}, nsgotest.Environment(core.Environment{OS: os}))
		if got != want {
			t.Errorf("isMobilePlatform on %s = %v, want %v", os, got, want)
		}
	}
}

func TestTimelineScrollBehaviorByOS(t *testing.T) {
	cases := []struct {
		os   core.OS
		want core.KeyboardDismissMode
	}{
		{core.OSIOS, core.KeyboardDismissInteractive},
		{core.OSAndroid, core.KeyboardDismissOnDrag},
		{core.OSLinux, core.KeyboardDismissOnDrag},
	}
	for _, tc := range cases {
		var got core.ScrollBehavior
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			got = timelineScrollBehavior(cx)
			return core.View{}
		}, nsgotest.Environment(core.Environment{OS: tc.os}))
		if got.KeyboardDismissMode != tc.want || got.KeyboardShouldPersistTaps != core.KeyboardTapsHandled {
			t.Errorf("timelineScrollBehavior(%s) = %+v, want dismiss=%v persist=%v", tc.os, got, tc.want, core.KeyboardTapsHandled)
		}
	}
}

func TestTouchHitSlop(t *testing.T) {
	resetUIScale(t)
	for _, tc := range []struct {
		os     core.OS
		idiom  core.Idiom
		target core.Points
	}{
		{core.OSLinux, core.IdiomDesktop, 32},
		{core.OSIOS, core.IdiomPhone, 44},
		{core.OSAndroid, core.IdiomPhone, 48},
	} {
		t.Run(string(tc.os), func(t *testing.T) {
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				if got := touchTargetSize(cx, 32); got != tc.target {
					t.Errorf("32pt target = %v, want %v", got, tc.target)
				}
				if got := touchTargetSize(cx, 52); got != 52 {
					t.Errorf("52pt target shrank to %v", got)
				}
				pad := (tc.target - 32) / 2
				if got := touchHitSlop(cx, 32); got != core.All(pad) {
					t.Errorf("hit slop = %+v, want all %v", got, pad)
				}
				if got := rowTouchHitSlop(cx, 32, 4); got != edgesXY(min(2, pad), pad) {
					t.Errorf("row hit slop = %+v for gap 4, target %v", got, tc.target)
				}
				return core.View{}
			}, nsgotest.Environment(core.Environment{OS: tc.os, Idiom: tc.idiom}))
		})
	}
}
