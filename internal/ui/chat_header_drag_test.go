// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func newHeaderTestApp(t *testing.T, width core.Points) (*App, *nsgotest.App) {
	t.Helper()
	return newHeaderTestAppIn(t, width, core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop})
}

func newHeaderTestAppIn(t *testing.T, width core.Points, env core.Environment) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!header:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "A room with a rather long name", Topic: "Topic"}
	})
	prefs := config.DefaultPreferences()
	// The call action is not in these prefs, so it is appended last and stays out of the way.
	prefs.RoomHeaderActions = []string{"jump_date", "search", "translate", "threads", "members", "attachments"}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.rtcSupportFn = func() calls.RTCSupport { return calls.RTCSupport{API: calls.RTCStable} }
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, 600), nsgotest.Environment(env))
	app.Post(func() {
		if a.isSinglePane() {
			a.activePane.Set(paneChat)
		}
	})
	app.Settle()
	return a, app
}

// headerDrag drags the view from names onto the centre of each view via
// names in turn, finding each as the drag reaches it.
func headerDrag(app *nsgotest.App, from string, via ...string) {
	src := app.Find(from).WindowFrame()
	at := core.Point{X: src.Size.Width / 2, Y: src.Size.Height / 2}
	f := app.Touch(from, at)
	for _, to := range via {
		app.Settle()
		dst := app.Find(to).WindowFrame()
		end := core.Point{X: dst.Origin.X + dst.Size.Width/2 - src.Origin.X, Y: dst.Origin.Y + dst.Size.Height/2 - src.Origin.Y}
		for i := 1; i <= 4; i++ {
			k := core.Points(i) / 4
			f.Move(core.Point{X: at.X + (end.X-at.X)*k, Y: at.Y + (end.Y-at.Y)*k})
		}
		at = end
	}
	f.Lift()
	app.Settle()
}

func TestHeaderDragAcrossOverflow(t *testing.T) {
	// Use a single pane so the available width is independent of sidebar preferences.
	a, app := newHeaderTestApp(t, 420)
	checkHeaderTargets(t, app, 32, "id:chat-jump-date", "label:Search this room", "id:chat-header-more")
	order := func(want ...headerAction) {
		t.Helper()
		var got []headerAction
		app.Post(func() { got = a.headerActions.Get() })
		app.Settle()
		if got = withoutThreads(got); !slices.Equal(got, want) {
			t.Fatalf("order %v, want %v", got, want)
		}
	}

	headerDrag(app, "label:Search this room", "label:Jump to date")
	order(headerSearch, headerJumpDate, headerTranslate, headerMembers, headerAttachments)

	app.Press("chat-header-more")
	if !app.Exists("role:menu") {
		t.Fatal("menu did not open")
	}
	headerDrag(app, "label:Members", "label:Jump to date")
	order(headerSearch, headerMembers, headerJumpDate, headerTranslate, headerAttachments)
	if app.Exists("role:menu") {
		t.Fatal("menu stayed open after a drop across the overflow edge")
	}

	headerDrag(app, "label:Search this room", "chat-header-more")
	order(headerMembers, headerJumpDate, headerSearch, headerTranslate, headerAttachments)
	if app.Exists("role:menu") {
		t.Fatal("menu the drag opened stayed open")
	}

	// Onto a menu item below the first, an action from the bar goes in
	// front of it, where the line shows, and the first folded one rises.
	headerDrag(app, "label:Jump to date", "chat-header-more", "label:Attachments")
	order(headerMembers, headerSearch, headerTranslate, headerJumpDate, headerAttachments)
}

func withoutThreads(order []headerAction) []headerAction {
	return slices.DeleteFunc(slices.Clone(order), func(act headerAction) bool { return act == headerThreads || act == headerCall })
}

func TestHeaderDragPreviewIsButtonSized(t *testing.T) {
	_, app := newHeaderTestAppIn(t, 420, core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop, Pointer: core.PointerCoarse})
	checkHeaderTargets(t, app, 32, "id:chat-jump-date", "label:Search this room", "id:chat-header-more")
	button := app.Find("label:Search this room").WindowFrame().Size
	for _, from := range []string{"label:Search this room", "label:Members"} {
		if from == "label:Members" {
			app.Press("chat-header-more")
		}
		f := app.Touch(from, core.Point{X: 16, Y: 16})
		f.Move(core.Point{X: 30, Y: 40})
		f.Move(core.Point{X: 40, Y: 80})
		app.Settle()
		if got := app.Find("chat-header-drag-preview").WindowFrame().Size; got != button {
			t.Errorf("%s: preview size %v", from, got)
		}
		f.Lift()
		app.Settle()
	}
}
