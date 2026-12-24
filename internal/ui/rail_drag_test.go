// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

type railMove struct {
	space id.RoomID
	to    int
}

// railTest is a rail with four ordered spaces and a space invite. Its
// reorder hook records each move and applies it to the store, as a
// successful write would.
type railTest struct {
	t     *testing.T
	a     *App
	st    *state.Store
	app   *nsgotest.App
	moves []railMove
	err   error
}

var railSpaces = []struct {
	id    id.RoomID
	name  string
	order string
}{
	{"!alpha:example.org", "Alpha", "b"},
	{"!beta:example.org", "Beta", "d"},
	{"!gamma:example.org", "Gamma", "f"},
	{"!delta:example.org", "Delta", "h"},
}

func newRailTest(t *testing.T, spaces int) *railTest {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		for _, sp := range railSpaces[:spaces] {
			s.Rooms[sp.id] = &state.Room{ID: sp.id, Name: sp.name, IsSpace: true, SpaceOrder: sp.order, HasSpaceOrder: true}
		}
		s.Invites["!invited:example.org"] = state.Invite{RoomID: "!invited:example.org", Name: "Invited", IsSpace: true}
		s.RebuildSpacesLocked()
	})
	rt := &railTest{t: t, st: st}
	rt.a = NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	rt.a.SetInitialRoom("!lobby:example.org")
	rt.a.reorderTopLevelSpaceFn = func(_ context.Context, spaceID id.RoomID, toIndex int) error {
		rt.moves = append(rt.moves, railMove{spaceID, toIndex})
		if rt.err != nil {
			return rt.err
		}
		rt.apply(spaceID, toIndex)
		return nil
	}
	rt.app = nsgotest.Start(t, rt.a.Root, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	rt.app.Settle()
	return rt
}

func (rt *railTest) apply(spaceID id.RoomID, toIndex int) {
	rt.st.WithLock(func(s *state.Store) {
		var items []state.SpaceOrderItem
		from := -1
		for _, sp := range s.Spaces {
			if sp.Kind != state.SpaceMatrix {
				continue
			}
			if sp.ID == spaceID {
				from = len(items)
			}
			r := s.Rooms[sp.ID]
			items = append(items, state.SpaceOrderItem{RoomID: sp.ID, Order: r.SpaceOrder, HasOrder: r.HasSpaceOrder})
		}
		for _, u := range state.PlanSpaceOrderMove(items, from, toIndex) {
			r := s.Rooms[u.RoomID]
			r.SpaceOrder, r.HasSpaceOrder = u.Order, true
		}
		s.RebuildSpacesLocked()
	})
	rt.a.NotifyStateChanged()
}

// order is the rail's labels top to bottom.
func (rt *railTest) order() []string {
	rt.t.Helper()
	labels := []string{"Home", "Direct Messages", "Space invite: Invited"}
	for _, sp := range railSpaces {
		if rt.app.Exists("label:" + sp.name) {
			labels = append(labels, sp.name)
		}
	}
	slices.SortStableFunc(labels, func(x, y string) int {
		fx, fy := rt.app.Find("label:"+x).WindowFrame(), rt.app.Find("label:"+y).WindowFrame()
		switch {
		case fx.Origin.Y < fy.Origin.Y:
			return -1
		case fx.Origin.Y > fy.Origin.Y:
			return 1
		}
		return 0
	})
	return labels
}

func (rt *railTest) wantOrder(want ...string) {
	rt.t.Helper()
	got := rt.order()
	full := append([]string{"Home", "Direct Messages", "Space invite: Invited"}, want...)
	if !slices.Equal(got, full) {
		rt.t.Fatalf("rail %v, want %v", got, full)
	}
}

func (rt *railTest) wantMoves(want ...railMove) {
	rt.t.Helper()
	if !slices.Equal(rt.moves, want) {
		rt.t.Fatalf("moves %v, want %v", rt.moves, want)
	}
}

// drag presses the view from names and moves through the centre of each
// view in via, finding each as the drag reaches it. The finger stays down.
func (rt *railTest) drag(from string, via ...string) *nsgotest.Finger {
	app := rt.app
	src := app.Find(from).WindowFrame()
	at := core.Point{X: src.Size.Width / 2, Y: src.Size.Height / 2}
	f := app.Touch(from, at)
	for _, to := range via {
		app.Settle()
		dst := app.Find(to).WindowFrame()
		rt.moveTo(f, &at, core.Point{X: dst.Origin.X + dst.Size.Width/2 - src.Origin.X, Y: dst.Origin.Y + dst.Size.Height/2 - src.Origin.Y})
	}
	app.Settle()
	return f
}

func (rt *railTest) moveTo(f *nsgotest.Finger, at *core.Point, end core.Point) {
	for i := 1; i <= 4; i++ {
		k := core.Points(i) / 4
		f.Move(core.Point{X: at.X + (end.X-at.X)*k, Y: at.Y + (end.Y-at.Y)*k})
	}
	*at = end
}

func TestSpaceRailDragReorders(t *testing.T) {
	rt := newRailTest(t, 4)
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
	homeBefore := rt.app.Find("label:Home").WindowFrame()
	inviteBefore := rt.app.Find("label:Space invite: Invited").WindowFrame()

	f := rt.drag("label:Alpha", "label:Beta", "label:Gamma")
	// The rail shows where the drop lands before anything is written.
	rt.wantOrder("Beta", "Gamma", "Alpha", "Delta")
	rt.wantMoves()
	if !rt.app.Exists("space-rail-drag-preview") {
		t.Fatal("no drag preview")
	}
	f.Lift()
	rt.app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 2})
	rt.wantOrder("Beta", "Gamma", "Alpha", "Delta")
	if rt.app.Exists("space-rail-drag-preview") {
		t.Fatal("preview stayed after the drop")
	}
	if rt.app.Find("label:Home").WindowFrame() != homeBefore || rt.app.Find("label:Space invite: Invited").WindowFrame() != inviteBefore {
		t.Fatal("Home or the space invite moved")
	}

	f = rt.drag("label:Delta", "label:Alpha", "label:Gamma", "label:Beta")
	f.Lift()
	rt.app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 2}, railMove{"!delta:example.org", 0})
	rt.wantOrder("Delta", "Beta", "Gamma", "Alpha")
}

func TestSpaceRailDropInGap(t *testing.T) {
	rt := newRailTest(t, 4)
	app := rt.app
	src := app.Find("label:Alpha").WindowFrame()
	at := core.Point{X: src.Size.Width / 2, Y: src.Size.Height / 2}
	f := app.Touch("label:Alpha", at)
	beta := app.Find("label:Beta").WindowFrame()
	rt.moveTo(f, &at, core.Point{X: beta.Origin.X + beta.Size.Width/2 - src.Origin.X, Y: beta.Origin.Y + beta.Size.Height/2 - src.Origin.Y})
	app.Settle()
	rt.wantOrder("Beta", "Alpha", "Gamma", "Delta")
	// The gap above Gamma belongs to no space, only to the list.
	gamma := app.Find("label:Gamma").WindowFrame()
	rt.moveTo(f, &at, core.Point{X: gamma.Origin.X + gamma.Size.Width/2 - src.Origin.X, Y: gamma.Origin.Y - 4 - src.Origin.Y})
	app.Settle()
	f.Lift()
	app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 1})
	rt.wantOrder("Beta", "Alpha", "Gamma", "Delta")
}

func TestSpaceRailClickSelects(t *testing.T) {
	rt := newRailTest(t, 4)
	rt.app.Press("label:Beta")
	rt.app.Settle()
	if got := rt.a.selectedSpace.Get(); got != "!beta:example.org" {
		t.Fatalf("selected %q", got)
	}
	// A press that moves less than the drag threshold is still a click.
	f := rt.app.Touch("label:Gamma", core.Point{X: 20, Y: 20})
	f.Move(core.Point{X: 21, Y: 22})
	f.Lift()
	rt.app.Settle()
	if got := rt.a.selectedSpace.Get(); got != "!gamma:example.org" {
		t.Fatalf("selected %q after a short press", got)
	}
	rt.wantMoves()
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
}

func TestSpaceRailCancelRestores(t *testing.T) {
	rt := newRailTest(t, 4)

	f := rt.drag("label:Alpha", "label:Beta", "label:Gamma")
	rt.wantOrder("Beta", "Gamma", "Alpha", "Delta")
	rt.app.Key("escape")
	rt.app.Settle()
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
	f.Lift()
	rt.app.Settle()
	rt.wantMoves()
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")

	f = rt.drag("label:Delta", "label:Gamma")
	f.Cancel()
	rt.app.Settle()
	rt.wantMoves()
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")

	// Home, DMs and the invite take no drop, and nor does the chat.
	for _, onto := range []string{"label:Home", "label:Direct Messages", "label:Space invite: Invited", "chat-composer"} {
		f = rt.drag("label:Beta", "label:Alpha", onto)
		f.Lift()
		rt.app.Settle()
		rt.wantMoves()
		rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
	}

	// A drop back where the drag started writes nothing.
	f = rt.drag("label:Beta", "label:Gamma", "label:Gamma")
	f.Lift()
	rt.app.Settle()
	rt.wantMoves()
	rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
}

func TestSpaceRailFixedItemsDoNotDrag(t *testing.T) {
	rt := newRailTest(t, 4)
	for _, from := range []string{"label:Home", "label:Direct Messages", "label:Space invite: Invited"} {
		f := rt.drag(from, "label:Beta", "label:Gamma")
		if rt.app.Exists("space-rail-drag-preview") {
			t.Fatalf("%s started a drag", from)
		}
		f.Lift()
		rt.app.Settle()
		rt.wantOrder("Alpha", "Beta", "Gamma", "Delta")
	}
	rt.wantMoves()
}

func TestSpaceRailDragPreviewIsAvatarSized(t *testing.T) {
	rt := newRailTest(t, 4)
	f := rt.drag("label:Gamma", "label:Beta")
	if got := rt.app.Find("space-rail-drag-preview").WindowFrame().Size; got.Width != 40 || got.Height != 40 {
		t.Fatalf("preview size %v", got)
	}
	f.Cancel()
	rt.app.Settle()
}

func TestSpaceRailMenuMoves(t *testing.T) {
	rt := newRailTest(t, 3)
	menu := func(name string, want ...string) {
		t.Helper()
		rt.app.RightClick("label:" + name)
		rt.app.Settle()
		var got []string
		for _, item := range []string{"Move Up", "Move Down"} {
			if rt.app.Exists("label:" + item) {
				got = append(got, item)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s menu %v, want %v", name, got, want)
		}
	}
	menu("Alpha", "Move Down")
	rt.app.Press("label:Move Down")
	rt.app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 1})
	rt.wantOrder("Beta", "Alpha", "Gamma")

	menu("Gamma", "Move Up")
	rt.app.Press("label:Move Up")
	rt.app.Settle()
	rt.wantOrder("Beta", "Gamma", "Alpha")

	menu("Gamma", "Move Up", "Move Down")
	rt.app.Key("escape")
	rt.app.Settle()
	menu("Alpha", "Move Up")
	rt.app.Key("escape")
	rt.app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 1}, railMove{"!gamma:example.org", 1})
}

func TestSpaceRailMenuHidesMovesForOneSpace(t *testing.T) {
	rt := newRailTest(t, 1)
	rt.app.RightClick("label:Alpha")
	rt.app.Settle()
	if !rt.app.Exists("label:Space Details") {
		t.Fatal("menu did not open")
	}
	if rt.app.Exists("label:Move Up") || rt.app.Exists("label:Move Down") {
		t.Fatal("a lone space offers moves")
	}
}

func TestSpaceRailReorderFailureRestores(t *testing.T) {
	rt := newRailTest(t, 3)
	rt.err = errors.New("boom")
	f := rt.drag("label:Alpha", "label:Beta")
	f.Lift()
	rt.app.Settle()
	rt.wantMoves(railMove{"!alpha:example.org", 1})
	rt.wantOrder("Alpha", "Beta", "Gamma")
	if got := rt.a.toastText.GetUntracked(); !strings.HasPrefix(got, "Could not move space: ") {
		t.Fatalf("toast %q", got)
	}
}

func TestSpaceRailMobileRequiresLongPressToDrag(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!alpha:example.org"] = &state.Room{ID: "!alpha:example.org", Name: "Alpha", IsSpace: true}
		s.Rooms["!beta:example.org"] = &state.Room{ID: "!beta:example.org", Name: "Beta", IsSpace: true}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(mobileTestEnv()))
	app.Settle()

	src := app.Find("label:Alpha").WindowFrame()
	dst := app.Find("label:Beta").WindowFrame()
	at := core.Point{X: src.Size.Width / 2, Y: src.Size.Height / 2}
	end := core.Point{X: dst.Origin.X + dst.Size.Width/2 - src.Origin.X, Y: dst.Origin.Y + dst.Size.Height/2 - src.Origin.Y}

	// Direct move without long press must NOT start a drag (stays a swipe/scroll).
	f := app.Touch("label:Alpha", at)
	f.Move(end)
	app.Settle()
	if app.Exists("space-rail-drag-preview") {
		t.Fatal("direct swipe on mobile started a drag instead of scrolling")
	}
	f.Lift()
	app.Settle()

	// Holding for touchDragHoldDelay arms the drag, and moving starts it.
	f = app.Touch("label:Alpha", at)
	app.Advance(touchDragHoldDelay)
	f.Move(end)
	app.Settle()
	if !app.Exists("space-rail-drag-preview") {
		t.Fatal("long press + move on mobile did not start drag")
	}
	if app.Exists("label:Space Details") {
		t.Fatal("context menu stayed open after starting drag")
	}
	f.Lift()
	app.Settle()
}
