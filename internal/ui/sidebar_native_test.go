// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestSidebarNativeRoomMenu(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless desktop popups")
	}
	const (
		room   = id.RoomID("!shared:example.org")
		other  = id.RoomID("!other:example.org")
		space  = id.RoomID("!space:example.org")
		first  = "id:room-sidebar-list >> text:Shared >> nth=0"
		second = "id:room-sidebar-list >> text:Shared >> nth=1"
	)
	for _, os := range []core.OS{core.OSMacOS, core.OSWindows} {
		t.Run(string(os), func(t *testing.T) {
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn, s.Account.Verified, s.Account.UserID = true, true, "@alice:example.org"
				s.Rooms[room] = &state.Room{ID: room, Name: "Shared", Tags: event.Tags{"u.alpha": {}, "u.beta": {}}, NotifyLevel: state.RoomNotifyMentions}
				s.Rooms[other] = &state.Room{ID: other, Name: "Other"}
				s.Rooms[space] = &state.Room{ID: space, Name: "Team", IsSpace: true}
				s.RebuildSpacesLocked()
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			a.SetInitialRoom(other)
			checks := 0
			a.canEditSpaceChildrenHook = func(sid id.RoomID) bool {
				checks++
				return sid == space
			}
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), desktopEnv(os))
			app.Settle()
			active := func(selector string) bool {
				t.Helper()
				for v := app.Find(selector); v != nil; v = v.Parent {
					if v.Style.Cursor == core.CursorPointer {
						return v.Style.Background == a.roles().Active
					}
				}
				t.Fatalf("no room row around %s", selector)
				return false
			}
			app.Hover(first)
			if checks != 0 {
				t.Fatalf("%d space permission checks before opening the menu", checks)
			}
			app.RightClickAt(first, core.Point{X: 2, Y: 2})
			if !app.Find(first).WindowFrame().Contains(app.PopupAt) || !active(first) || active(second) {
				t.Fatalf("popup at %v should highlight only the first occurrence", app.PopupAt)
			}
			menuItemAt(t, app.PopupMenu, "Organize", "Add to Space…")
			menuItemAt(t, app.PopupMenu, "Organize", "Tags…")
			if m := menuItemAt(t, app.PopupMenu, "Notifications", "Mentions & Keywords"); !m.Radio || !m.Checked {
				t.Fatalf("notification choice = %+v", m)
			}
			app.Hover(second)
			if checks != 1 {
				t.Fatalf("space permission checks = %d, want 1", checks)
			}
			app.ClosePopup()
			if active(first) || a.selectedRoom.Get() != other {
				t.Fatal("closing the menu left the wrong room highlighted")
			}
			app.RightClick(second)
			app.ChoosePopup("More", "Copy Room ID")
			if app.Clipboard != string(room) || active(second) {
				t.Fatalf("copied %q, expected %q and a closed menu", app.Clipboard, room)
			}
			app.RightClick(first)
			app.ChoosePopup("Leave Room")
			if got, ok := modalPayload[id.RoomID](a, "leave-room"); !ok || got != room {
				t.Fatalf("leave target = %q, want %q", got, room)
			}
		})
	}
}

func TestSidebarNativeRoomMenuRecycledOccurrence(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless desktop popups")
	}
	const room = id.RoomID("!shared:example.org")
	const title = "id:room-sidebar-list >> text:Shared"
	env := core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 1100, 720, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "Shared", Tags: event.Tags{"u.alpha": {}, "u.beta": {}}}
	})
	a.setTagCollapsed("u.beta", true)
	app.Settle()
	cell := app.Find(title).ID
	app.RightClick(title)
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.CollapsedTags = []string{"u.alpha"} })
	app.Settle()
	if app.Find(title).ID != cell {
		t.Fatal("expected the same cell to be reused under the other tag")
	}
	app.ChoosePopup("More", "Copy Room ID")
	if app.Clipboard != "" {
		t.Fatal("stale action ran on the recycled occurrence")
	}
	app.RightClick(title)
	app.ChoosePopup("More", "Copy Room ID")
	if app.Clipboard != string(room) {
		t.Fatalf("fresh menu copied %q", app.Clipboard)
	}
}
