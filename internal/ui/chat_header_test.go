// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func TestNormalizeHeaderActions(t *testing.T) {
	got := normalizeHeaderActions([]string{"members", "bogus", "search", "members"})
	want := []headerAction{headerMembers, headerSearch, headerCall, headerTranslate, headerThreads, headerAttachments, headerJumpDate}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestChatHeaderDefaultOverflow(t *testing.T) {
	a, app := newJumpDateTestApp(t)
	app.Resize(460, 720)
	a.activePane.Set(paneChat)
	app.Settle()
	app.Find("label:Search this room")
	app.Press("id:chat-header-more")
	app.Settle()
	app.Press("role:menu >> label:Jump to date")
	app.Settle()
	app.Find("id:chat-jump-date-calendar")
}

func TestMoveHeaderAction(t *testing.T) {
	order := []headerAction{headerJumpDate, headerSearch, headerThreads}
	if got := moveHeaderAction(order, headerJumpDate, headerThreads); !slices.Equal(got, []headerAction{headerSearch, headerThreads, headerJumpDate}) {
		t.Fatalf("forward: %v", got)
	}
	if got := moveHeaderAction(order, headerThreads, headerJumpDate); !slices.Equal(got, []headerAction{headerThreads, headerJumpDate, headerSearch}) {
		t.Fatalf("backward: %v", got)
	}
	if order[0] != headerJumpDate {
		t.Fatal("moved in place")
	}
}

func TestHeaderShownActions(t *testing.T) {
	const chrome = 100
	for _, tc := range []struct {
		bar  core.Points
		want int
	}{
		{1000, 5},
		{600, 5},
		{500, 3},
		{400, 1},
		{200, 0},
	} {
		if got := headerActionsThatFit(nil, 5, tc.bar, chrome); got != tc.want {
			t.Errorf("bar %v: got %d, want %d", tc.bar, got, tc.want)
		}
	}
}

func TestChatHeaderActionsInFirstBatch(t *testing.T) {
	// Inspect each batch before any posted work or subsequent commit can fix it.
	root := core.NewRoot(core.RootOptions{
		CheckCommits: true,
		Post:         func(func()) {},
		Report:       func(err error) { t.Error(err) },
	})
	t.Cleanup(root.Dispose)
	tree := core.NewTree(root, core.ApproxTextEngine{})
	tree.SetEnvironment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop})
	resize := func(width core.Points) {
		tree.Resize(core.Size{Width: width, Height: 600}, core.Geometry{})
	}
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 616
	prefs.RoomHeaderActions = []string{"call"}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), state.NewStore())
	a.rtcSupportFn = func() calls.RTCSupport { return calls.RTCSupport{API: calls.RTCStable} }
	resize(616)
	tree.Mount(func(cx *core.Scope) core.Node {
		view := a.Root(cx).(core.View)
		room := func() state.Room { return state.Room{Name: "Lobby"} }
		view.Children = []core.Node{a.chatHeaderBar(cx, room, roomEnterMotion{})}
		return view
	})
	buttonsInBatch := func() []string {
		t.Helper()
		batch := tree.Commit()
		if batch == nil {
			t.Fatal("missing header batch")
		}
		var ids []string
		for _, item := range batch.Items {
			if p := item.ViewProps; p != nil && p.TestID != "" {
				ids = append(ids, p.TestID)
			}
		}
		return ids
	}

	// Six actions fit at 616pt. The first batch must not even transiently
	// mount overflow for a zero-width header.
	if ids := buttonsInBatch(); !slices.Contains(ids, "chat-header-call") || slices.Contains(ids, "chat-header-more") {
		t.Fatalf("616pt: expected call without overflow, got %v", ids)
	}
	resize(615)
	if ids := buttonsInBatch(); !slices.Contains(ids, "chat-header-more") {
		t.Fatalf("615pt: expected overflow to mount, got %v", ids)
	}
	// At 375pt even the first action folds. One more point brings it back.
	resize(375)
	buttonsInBatch()
	resize(376)
	if ids := buttonsInBatch(); !slices.Contains(ids, "chat-header-call") {
		t.Fatalf("376pt: expected call to remount, got %v", ids)
	}
}

func TestMoveHeaderActionBefore(t *testing.T) {
	order := []headerAction{headerJumpDate, headerSearch, headerThreads}
	if got := moveHeaderActionBefore(order, headerJumpDate, headerThreads); !slices.Equal(got, []headerAction{headerSearch, headerJumpDate, headerThreads}) {
		t.Fatalf("forward: %v", got)
	}
	if got := moveHeaderActionBefore(order, headerThreads, headerSearch); !slices.Equal(got, []headerAction{headerJumpDate, headerThreads, headerSearch}) {
		t.Fatalf("backward: %v", got)
	}
}
