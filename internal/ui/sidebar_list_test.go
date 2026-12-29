// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestSidebarListMountsOnlyWindow(t *testing.T) {
	const count = 200
	const list = "id:room-sidebar-list"
	a, _, app := newInviteTestApp(t, 1200, 600, func(s *state.Store) {
		for i := range count {
			rid := id.RoomID(fmt.Sprintf("!window-%03d:example.org", i))
			tag := event.RoomTag(fmt.Sprintf("u.group%d", i/50))
			s.Rooms[rid] = &state.Room{ID: rid, Name: fmt.Sprintf("Window %03d", i), Tags: event.Tags{tag: {}}}
		}
	})
	checkWindow := func() {
		t.Helper()
		// QueryMounted also counts clipped rows and hidden spare cells.
		if mounted := len(app.QueryMounted(list + " >> text:/^Window [0-9]{3}$/")); mounted == 0 || mounted >= count/4 {
			t.Fatalf("mounted %d of %d room titles in a 600 pt window", mounted, count)
		}
	}
	app.Press(list + " >> text:Window 000")
	checkWindow()
	view := app.Find(list)
	app.ScrollTo(list, core.Point{Y: view.Content.Height - view.Frame.Size.Height})
	app.Settle()
	checkWindow()
	app.Press(list + " >> text:Window 199")
	if got := a.selectedRoom.Get(); got != "!window-199:example.org" {
		t.Fatalf("recycled row opened %q", got)
	}
}

func TestSidebarListCollapseKeepsFollowingRows(t *testing.T) {
	a, st, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms["!desk:example.org"] = &state.Room{ID: "!desk:example.org", Name: "Desk", Tags: event.Tags{"u.work": {}}}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
	})
	const sidebar = "id:room-sidebar-list >> text:"
	lobby := app.Find(sidebar + "Lobby").ID
	groups := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	check := func(expanded bool, want ...sidebarRowKind) {
		t.Helper()
		var got []sidebarRowKind
		for _, row := range a.sidebarRows(groups, nil, nil) {
			got = append(got, row.kind)
		}
		if !slices.Equal(got, want) || app.Exists(sidebar+"Desk") != expanded {
			t.Fatalf("expanded=%v: rows %v, want %v", expanded, got, want)
		}
		if app.Find(sidebar+"Lobby").ID != lobby {
			t.Fatal("folding a tag remounted the following room")
		}
	}
	check(true, sidebarTagHeader, sidebarRoom, sidebarHomeDivider, sidebarRoom)
	app.Press(sidebar + "work")
	check(false, sidebarTagHeader, sidebarHomeDivider, sidebarRoom)
	app.Press(sidebar + "work")
	check(true, sidebarTagHeader, sidebarRoom, sidebarHomeDivider, sidebarRoom)
}

func TestSidebarListDuplicateRoomKeysAndSelection(t *testing.T) {
	const shared = id.RoomID("!shared:example.org")
	a, st, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[shared] = &state.Room{ID: shared, Name: "Shared", Tags: event.Tags{"u.alpha": {}, "u.beta": {}}}
		s.Rooms["!other:example.org"] = &state.Room{ID: "!other:example.org", Name: "Other"}
	})
	groups := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	var keys []sidebarRowKey
	for _, row := range a.sidebarRows(groups, nil, nil) {
		if key := row.key(); key.roomID == shared {
			keys = append(keys, key)
		}
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("shared room keys = %+v, want two distinct occurrences", keys)
	}
	const sidebar = "id:room-sidebar-list >> text:"
	for i := range keys {
		app.Press(sidebar + "Other")
		app.Press(fmt.Sprintf("%sShared >> nth=%d", sidebar, i))
		if got := a.selectedRoom.Get(); got != shared {
			t.Fatalf("occurrence %d opened %q", i, got)
		}
		titles := app.Query(sidebar + "Shared")
		if len(titles) != 2 {
			t.Fatalf("got %d visible occurrences, want 2", len(titles))
		}
		for _, title := range titles {
			if title.TextStyle.Font.Weight != core.FontWeightBold {
				t.Fatal("both occurrences should reflect selection")
			}
		}
	}
	second := app.Find(sidebar + "Shared >> nth=1").ID
	app.Press(sidebar + "alpha")
	if app.Find(sidebar+"Shared").ID != second {
		t.Fatal("collapsing the first group replaced the second occurrence")
	}
}
