// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newUserDeckTestApp(t *testing.T, w, h core.Points) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
		}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(w, h))
	app.Advance(0)
	return a, app
}

func TestUserDeckMobileModePushesUserBarAndSwitchesModes(t *testing.T) {
	a, app := newUserDeckTestApp(t, 380, 800)
	if !a.isMobileLayout() {
		t.Fatalf("expected mobile layout at 380x800, got mode=%v", a.layoutMode())
	}

	barBefore := app.Find("id:user-bar").Bounds()

	// Tap user chip: opens account deck under user-bar and pushes user-bar upward.
	app.Press("id:account-switcher-trigger")
	app.Advance(300 * time.Millisecond)

	if got := a.userDeckMode(); got != userDeckAccount {
		t.Fatalf("userDeckMode = %q, want %q", got, userDeckAccount)
	}
	barAccount := app.Find("id:user-bar").Bounds()
	if barAccount.Origin.Y >= barBefore.Origin.Y-100 {
		t.Fatalf("user-bar did not rise when deck opened: before Y=%v after Y=%v", barBefore.Origin.Y, barAccount.Origin.Y)
	}
	app.Find("id:user-deck-panel >> id:user-hub-quick-actions")
	app.Find("id:user-deck-panel >> id:user-hub-qr")
	app.Find("id:user-deck-panel >> id:user-hub-theme")
	app.Find("id:user-deck-panel >> id:account-switcher-copy-id")
	app.Find("id:user-deck-panel >> id:account-switcher-devices")

	// Tap connection icon: switches deck directly to connection mode at the same aligned height.
	app.Press("id:conn-status")
	app.Advance(300 * time.Millisecond)
	if got := a.userDeckMode(); got != userDeckConn {
		t.Fatalf("userDeckMode = %q, want %q", got, userDeckConn)
	}
	if app.Exists("id:user-hub-quick-actions") {
		t.Fatal("account hub must unmount when switched to connection deck")
	}
	barConn := app.Find("id:user-bar").Bounds()
	if barConn.Origin.Y != barAccount.Origin.Y {
		t.Fatalf("connection deck height mismatch: account bar Y=%v, conn bar Y=%v", barAccount.Origin.Y, barConn.Origin.Y)
	}

	// Tap transfers icon: switches deck directly to transfers mode at the same aligned height.
	app.Press("id:sidebar-transfers")
	app.Advance(300 * time.Millisecond)
	if got := a.userDeckMode(); got != userDeckTransfers {
		t.Fatalf("userDeckMode = %q, want %q", got, userDeckTransfers)
	}
	app.Find("id:user-deck-panel >> id:user-deck-transfers")
	barTransfers := app.Find("id:user-bar").Bounds()
	if barTransfers.Origin.Y != barAccount.Origin.Y {
		t.Fatalf("transfers deck height mismatch: account bar Y=%v, transfers bar Y=%v", barAccount.Origin.Y, barTransfers.Origin.Y)
	}

	// Tap scrim over room list: dismisses deck and lowers user-bar back down.
	app.Press("id:user-deck-scrim")
	app.Advance(300 * time.Millisecond)
	if got := a.userDeckMode(); got != userDeckClosed {
		t.Fatalf("scrim press left userDeckMode = %q, want closed", got)
	}
	barClosed := app.Find("id:user-bar").Bounds()
	if barClosed.Origin.Y < barBefore.Origin.Y-2 {
		t.Fatalf("user-bar did not return to bottom: before Y=%v closed Y=%v", barBefore.Origin.Y, barClosed.Origin.Y)
	}
}

func TestUserHubCompactViewUsesPopoverNotDeck(t *testing.T) {
	// 600pt is single-pane compact (layoutNarrow), not mobile (layoutMobile).
	a, app := newUserDeckTestApp(t, 600, 800)
	if !a.isSinglePane() || a.isMobileLayout() {
		t.Fatalf("expected compact single-pane (not mobile) at 600x800, got mode=%v", a.layoutMode())
	}

	app.Press("id:account-switcher-trigger")
	app.Advance(200 * time.Millisecond)

	if got := a.userDeckMode(); got != userDeckClosed {
		t.Fatalf("compact view must not open bottom deck, got %q", got)
	}
	app.Find("id:account-switcher-popover >> id:user-hub-quick-actions")
}

func TestUserHubDesktopModeUsesPopoverNotDeck(t *testing.T) {
	a, app := newUserDeckTestApp(t, 1024, 720)
	if a.isSinglePane() {
		t.Fatal("expected multi-pane desktop mode at 1024x720")
	}

	app.Press("id:account-switcher-trigger")
	app.Advance(200 * time.Millisecond)

	if got := a.userDeckMode(); got != userDeckClosed {
		t.Fatalf("desktop mode must not open bottom deck, got %q", got)
	}
	app.Find("id:account-switcher-popover >> id:user-hub-quick-actions")
	app.Find("id:account-switcher-popover >> id:user-hub-qr")
	app.Find("id:account-switcher-popover >> id:user-hub-theme")
	app.Find("id:account-switcher-popover >> id:account-switcher-copy-id")
	app.Find("id:account-switcher-popover >> id:account-switcher-devices")
	app.Find("id:account-switcher-popover >> id:account-switcher-logout")
}

func TestUserDeckPreservesBottomSafeAreaEdgeToEdge(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
		}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(380, 800), nsgotest.Environment(env))
	app.Advance(0)

	// Closed: user-bar extends flush to the bottom edge (including the 34pt safe area),
	// and the collapsed deck panel takes 0 height (no double bottom inset).
	bar := app.Find("id:user-bar").Bounds()
	if barBottom := bar.Origin.Y + bar.Size.Height; barBottom < 799 {
		t.Fatalf("closed user-bar bottom = %v, want 800 (flush to screen edge)", barBottom)
	}
	if bar.Size.Height < uiPt(60)+33 {
		t.Fatalf("closed user-bar height = %v, want 60+34 safe area", bar.Size.Height)
	}

	// Open: user-deck-panel takes over the bottom safe area flush to 800,
	// and user-bar sits flush right above it without keeping extra bottom inset.
	app.Press("id:account-switcher-trigger")
	app.Advance(300 * time.Millisecond)

	barOpen := app.Find("id:user-bar").Bounds()
	deckOpen := app.Find("id:user-deck-panel").Bounds()
	if deckBottom := deckOpen.Origin.Y + deckOpen.Size.Height; deckBottom < 799 {
		t.Fatalf("open user-deck-panel bottom = %v, want 800", deckBottom)
	}
	if barOpen.Size.Height > uiPt(62) {
		t.Fatalf("open user-bar height = %v, expected ~60 without bottom safe area", barOpen.Size.Height)
	}
}

func TestUserDeckAndroidBackGestureClosesExpandedPanel(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
		}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(380, 800), nsgotest.Environment(env))
	app.Advance(0)

	// At root room list with deck closed, root back handler does not take back
	// so Android can run its native back-to-home gesture.
	if a.canHandleBack(a.rootCx) {
		t.Fatal("canHandleBack = true at root room list with deck closed, want false")
	}

	// Expand the bottom deck on the room list.
	app.Press("id:account-switcher-trigger")
	app.Advance(300 * time.Millisecond)
	if got := a.userDeckMode(); got != userDeckAccount {
		t.Fatalf("userDeckMode = %q, want %q", got, userDeckAccount)
	}
	if !a.canHandleBack(a.rootCx) {
		t.Fatal("canHandleBack = false while bottom deck is expanded, want true")
	}

	height := func() core.Points { return app.Find("id:user-deck-panel").WindowFrame().Size.Height }
	full := height()
	preview := app.StartBack(core.BackEdgeRight, 0)
	preview.Progress(0.5)
	if got := height(); !near(got, full/2) {
		t.Fatalf("preview height = %v, want half of %v", got, full)
	}
	preview.Cancel()
	app.Settle()
	if !near(height(), full) || a.userDeckMode() != userDeckAccount {
		t.Fatal("cancel failed to restore account panel")
	}
	// Completing an Android back gesture dismisses the expanded bottom deck.
	g := app.StartBack(core.BackEdgeLeft, 0.2)
	g.Progress(0.8)
	g.Finish()
	app.Advance(300 * time.Millisecond)

	if got := a.userDeckMode(); got != userDeckClosed {
		t.Fatalf("after back gesture userDeckMode = %q, want closed", got)
	}
	if a.canHandleBack(a.rootCx) {
		t.Fatal("canHandleBack = true after bottom deck closed, want false")
	}
}

func TestUserDeckSwipeDownDismisses(t *testing.T) {
	a, app := newUserDeckTestApp(t, 380, 800)
	before := app.Find("id:user-bar").Bounds()
	app.Press("id:account-switcher-trigger")
	app.Advance(time.Second)

	app.Pan("id:user-deck-panel", core.Point{Y: 60}, core.Point{Y: 260})
	app.Advance(time.Second)
	if got := a.userDeckMode(); got != userDeckClosed {
		t.Fatalf("userDeckMode after swiping down = %q, want closed", got)
	}
	if app.Exists("id:user-deck-panel") {
		t.Fatal("user-deck-panel stayed mounted after the swipe")
	}
	if got := app.Find("id:user-bar").Bounds(); got != before {
		t.Fatalf("user-bar after the swipe = %+v, want %+v", got, before)
	}
}

func TestKeyboardCoversUserBar(t *testing.T) {
	_, app := newUserDeckTestApp(t, 380, 800)
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	app.SetEnvironment(env)
	app.Advance(time.Second)
	before := app.Find("id:user-bar").Bounds()
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Advance(time.Second)
	if got := app.Find("id:user-bar").Bounds(); got.Origin.Y != before.Origin.Y {
		t.Fatalf("keyboard moved user-bar from Y=%v to Y=%v", before.Origin.Y, got.Origin.Y)
	}
}
