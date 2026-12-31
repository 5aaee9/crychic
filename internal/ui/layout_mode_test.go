// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestLayoutModeMatchesHeaderThresholdAcrossScales(t *testing.T) {
	resetUIScale(t)
	for _, scale := range []int{80, 100, 125, 150} {
		setUIScale(scale)
		thresh := mobileLayoutThreshold()
		chrome := uiPt(headerSinglePaneChrome)
		n := len(defaultHeaderActions)

		below := thresh - 1
		if got := layoutModeForWidth(below); got != layoutMobile {
			t.Errorf("scale %d%%: width %v = %v, want mobile", scale, below, got)
		}
		if shown := headerActionsThatFit(nil, n, below, chrome); shown > 1 {
			t.Errorf("scale %d%%: headerShownActions at %v (mobile) = %d, want <= 1", scale, below, shown)
		}

		at := thresh
		if got := layoutModeForWidth(at); got != layoutNarrow {
			t.Errorf("scale %d%%: width %v = %v, want narrow", scale, at, got)
		}
		if shown := headerActionsThatFit(nil, n, at, chrome); shown < 2 {
			t.Errorf("scale %d%%: headerShownActions at %v (narrow) = %d, want >= 2", scale, at, shown)
		}

		if got := layoutModeForWidth(uiPt(narrowLayoutMaxWidth) - 1); got != layoutNarrow {
			t.Errorf("scale %d%%: just below narrow max = %v, want narrow", scale, got)
		}
		if got := layoutModeForWidth(uiPt(narrowLayoutMaxWidth)); got != layoutHalf {
			t.Errorf("scale %d%%: at narrow max = %v, want half", scale, got)
		}
		if got := layoutModeForWidth(uiPt(halfLayoutMaxWidth) - 1); got != layoutHalf {
			t.Errorf("scale %d%%: just below half max = %v, want half", scale, got)
		}
		if got := layoutModeForWidth(uiPt(halfLayoutMaxWidth)); got != layoutFull {
			t.Errorf("scale %d%%: at half max = %v, want full", scale, got)
		}
		if got := layoutModeForWidth(0); got != layoutFull {
			t.Errorf("scale %d%%: zero width = %v, want full", scale, got)
		}
	}
}

func TestLayoutModeTransitionsOnResize(t *testing.T) {
	resetUIScale(t)
	const rid = id.RoomID("!lobby:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720), nsgotest.Environment(env))
	app.Settle()

	if a.layoutMode() != layoutFull || !a.allowsRightPane() || a.isSinglePane() || a.isMobileLayout() {
		t.Fatalf("at 1200: mode=%v", a.layoutMode())
	}

	app.Resize(900, 720)
	app.Settle()
	if a.layoutMode() != layoutHalf || a.allowsRightPane() || a.isSinglePane() || a.isMobileLayout() {
		t.Fatalf("at 900: mode=%v", a.layoutMode())
	}

	app.Resize(600, 720)
	app.Settle()
	if a.layoutMode() != layoutNarrow || a.allowsRightPane() || !a.isSinglePane() || a.isMobileLayout() {
		t.Fatalf("at 600: mode=%v", a.layoutMode())
	}

	app.Resize(400, 720)
	app.Settle()
	if a.layoutMode() != layoutMobile || a.allowsRightPane() || !a.isSinglePane() || !a.isMobileLayout() {
		t.Fatalf("at 400: mode=%v", a.layoutMode())
	}
}

// TestPanesReachScreenEdges checks that the side panes' colors run on under
// the status bar, a display cutout and the home indicator, while their
// controls and the conversation stay clear of them.
func TestPanesReachScreenEdges(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	cases := []struct {
		name          string
		idiom         core.Idiom
		width, height core.Points
		safe          core.Edges
	}{
		{"phone", core.IdiomPhone, 402, 874, core.Edges{Top: 62, Bottom: 34}},
		{"phone on its side", core.IdiomPhone, 874, 402, core.Edges{Left: 62, Right: 62, Bottom: 20}},
		{"tablet", core.IdiomTablet, 1366, 1024, core.Edges{Top: 32, Bottom: 20}},
		{"wide window beside a cutout", core.IdiomTablet, 1366, 1024, core.Edges{Left: 40, Right: 40}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := core.Environment{OS: core.OSIOS, Idiom: tc.idiom, Locale: "en-US", SafeArea: tc.safe}
			a, app := newMobileFullScreenTestApp(t, env, tc.width, tc.height, func(s *state.Store) {
				s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
			})
			edges := func(selector string) core.Edges {
				t.Helper()
				f := app.Find(selector).WindowFrame()
				return core.Edges{
					Left:   f.Origin.X,
					Top:    f.Origin.Y,
					Right:  tc.width - f.Origin.X - f.Size.Width,
					Bottom: tc.height - f.Origin.Y - f.Size.Height,
				}
			}
			requireClear := func(selector string) {
				t.Helper()
				if e := edges(selector); e.Left < tc.safe.Left || e.Top < tc.safe.Top || e.Right < tc.safe.Right || e.Bottom < tc.safe.Bottom {
					t.Errorf("%s is %+v from the screen's edges, want at least %+v", selector, e, tc.safe)
				}
			}

			if e := edges("id:space-rail-container"); e.Left != 0 || e.Top != 0 {
				t.Errorf("space rail is %+v from the screen's edges, want its color in the top left corner", e)
			}
			if e := edges("id:user-bar"); e.Left != 0 || e.Bottom != 0 || (a.isSinglePane() && e.Right != 0) {
				t.Errorf("account bar is %+v from the screen's edges, want its color at the bottom", e)
			}
			requireClear("label:Home")
			requireClear("text:Home")
			requireClear("id:room-sidebar-list")
			requireClear("label:Account & Settings")

			a.selectRoom(rid)
			app.Advance(300 * time.Millisecond)
			requireClear("id:chat-timeline-scroll")
			requireClear("id:chat-composer")

			if !a.allowsRightPane() {
				return
			}
			a.rightPane.Set("members")
			app.Advance(300 * time.Millisecond)
			if e := edges("id:right-sidebar"); e.Top != 0 || e.Right != 0 || e.Bottom != 0 {
				t.Errorf("right sidebar is %+v from the screen's edges, want its color on the right", e)
			}
			requireClear("text:Members")
			requireClear("id:right-sidebar >> label:Close")
		})
	}
}

// TestCollapsedRailKeepsCutoutClear checks that the room list takes the
// collapsed space rail's place without moving under a display cutout or
// moving the conversation.
func TestCollapsedRailKeepsCutoutClear(t *testing.T) {
	const cutout = 62
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Left: cutout, Bottom: 20}}
	_, app := newMobileFullScreenTestApp(t, env, 874, 402, nil)
	list := app.Find("id:room-sidebar-list").WindowFrame()
	if want := core.Points(cutout) + uiPt(spaceRailWidth); !near(list.Origin.X, want) {
		t.Fatalf("room list starts at %v beside the space rail, want %v", list.Origin.X, want)
	}

	app.Press("id:sidebar-toggle-rail")
	app.Advance(300 * time.Millisecond)
	collapsed := app.Find("id:room-sidebar-list").WindowFrame()
	if collapsed.Origin.X != cutout {
		t.Errorf("room list starts at %v with the space rail collapsed, want %v", collapsed.Origin.X, cutout)
	}
	if got, want := collapsed.Origin.X+collapsed.Size.Width, list.Origin.X+list.Size.Width; got != want {
		t.Errorf("room list ends at %v with the space rail collapsed, want %v as before", got, want)
	}
}

// TestLoginPageClearsSafeArea checks that the sign-in page keeps its own
// buttons off the status bar and the home indicator.
func TestLoginPageClearsSafeArea(t *testing.T) {
	const height, statusBar, indicator = 874, 62, 34
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: statusBar, Bottom: indicator}}
	_, app := newMobileFullScreenTestApp(t, env, 402, height, func(s *state.Store) { s.Account.LoggedIn = false })
	if y := app.Find("id:login-proxy-button").WindowFrame().Origin.Y; y < statusBar {
		t.Errorf("proxy button starts at %v, want below the status bar at %v", y, statusBar)
	}
	body := app.Find("id:login-body").WindowFrame()
	if bottom := body.Origin.Y + body.Size.Height; bottom != height-indicator {
		t.Errorf("sign-in page ends at %v, want at the home indicator at %v", bottom, height-indicator)
	}
}
