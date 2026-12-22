// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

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
		if shown := headerShownActions(n, below, chrome); shown > 1 {
			t.Errorf("scale %d%%: headerShownActions at %v (mobile) = %d, want <= 1", scale, below, shown)
		}

		at := thresh
		if got := layoutModeForWidth(at); got != layoutNarrow {
			t.Errorf("scale %d%%: width %v = %v, want narrow", scale, at, got)
		}
		if shown := headerShownActions(n, at, chrome); shown < 2 {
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
