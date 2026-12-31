// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func requireDoubleSizeLine(t *testing.T, line *nsgotest.View, base core.Points) {
	t.Helper()
	want := uiPt(base) * 2
	if !near(line.TextStyle.Font.Size, want) || line.MaxLines != 1 || line.Ellipsize != core.EllipsizeTail {
		t.Fatalf("%q: font %v, max lines %d, ellipsize %v; want %v and one tail-elided line", line.Text, line.TextStyle.Font.Size, line.MaxLines, line.Ellipsize, want)
	}
	// The headless text engine measures a natural line at 1.2 em.
	if b := line.Bounds(); b.Size.Width <= 0 || b.Size.Height+0.5 < want*1.2 {
		t.Fatalf("%q: bounds %+v clip a %v pt line", line.Text, b, want)
	}
}

func requireSeparateChildren(t *testing.T, parent *nsgotest.View, children ...*nsgotest.View) {
	t.Helper()
	box := parent.Bounds()
	for i, child := range children {
		b := child.Bounds()
		if b.Origin.X < box.Origin.X-0.5 || b.Origin.Y < box.Origin.Y-0.5 || b.Origin.X+b.Size.Width > box.Origin.X+box.Size.Width+0.5 || boundsBottom(b) > boundsBottom(box)+0.5 {
			t.Fatalf("child %d %+v outside %+v", i, b, box)
		}
		for j, prev := range children[:i] {
			if boundsOverlap(prev.Bounds(), b) {
				t.Fatalf("children %d %+v and %d %+v overlap", j, prev.Bounds(), i, b)
			}
		}
	}
}

func TestLargeTextSidebar(t *testing.T) {
	resetUIScale(t)
	const space = id.RoomID("!team:example.org")
	const name = "Team discussion and announcements"
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", FontScale: 2}
	a, app := newMobileFullScreenTestApp(t, env, 320, 740, func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: name, IsSpace: true}
		s.Rooms["!general:example.org"] = &state.Room{ID: "!general:example.org", Name: "General"}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.SpaceEdges[space] = []id.RoomID{"!general:example.org", "!lobby:example.org"}
	})
	a.selectSpace(space)
	app.Settle()
	header := app.Find("id:sidebar-header")
	title := app.Find("id:sidebar-header >> text:" + name)
	requireDoubleSizeLine(t, title, 15.5)
	search, sortButton := app.Find("id:sidebar-search"), app.Find("id:sidebar-view")
	requireSeparateChildren(t, header, title, search, sortButton)
	for _, target := range []*nsgotest.View{search, sortButton} {
		if b := target.Bounds(); !near(b.Size.Width, uiPt(32)) || !near(b.Size.Height, uiPt(32)) {
			t.Fatalf("Android header target: %+v", b)
		}
	}
	if pill := app.Find("id:sidebar-filter-unread").Bounds(); boundsBottom(header.Bounds()) > pill.Origin.Y || pill.Size.Height < uiPt(25) || pill.Size.Height >= 48 {
		t.Fatalf("space header %+v, unread filter %+v", header.Bounds(), pill)
	}
	requireSeparateChildren(t, app.Find("id:user-bar"), app.Find("id:account-switcher-trigger"), app.Find("id:sidebar-transfers"))
	const list = "id:room-sidebar-list"
	first := app.Find(list + " >> text:General")
	second := app.Find(list + " >> text:Lobby")
	requireSeparateChildren(t, app.Find(list), first, second)
	// The list's estimate is smaller than a double-size heading and preview.
	y1, y2 := first.Bounds().Origin.Y, second.Bounds().Origin.Y
	if max(y1, y2)-min(y1, y2) < uiPt(22+19)*2 {
		t.Fatalf("room rows at %v and %v leave no space for the preview", y1, y2)
	}
	for _, title := range []*nsgotest.View{first, second} {
		if !near(title.TextStyle.Font.Size, uiPt(14.5)*2) || !near(title.Bounds().Size.Height, uiPt(22)*2) {
			t.Fatalf("room %q: font %v in %+v", title.Text, title.TextStyle.Font.Size, title.Bounds())
		}
	}
}

func TestLargeTextMemberFooter(t *testing.T) {
	resetUIScale(t)
	const room = id.RoomID("!room:example.org")
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", FontScale: 2}
	a, app := newMobileFullScreenTestApp(t, env, 320, 740, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "General"}
		s.Members[room] = []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice"}, {UserID: "@bob:example.org", DisplayName: "Bob"}}
	})
	a.thirdPartyInviteHooks = &thirdPartyInviteTestHooks{invites: func(id.RoomID) []roomstate.ThirdPartyInvite {
		return []roomstate.ThirdPartyInvite{{Token: "invite"}}
	}}
	a.selectRoom(room)
	settleMobileFullScreenDialog(t, app)
	a.openRightPane("members")
	settleMobileFullScreenDialog(t, app)
	footer := app.Find("id:member-list-footer")
	count := app.Find("id:member-list-footer >> text:2 members")
	requireDoubleSizeLine(t, count, 12)
	invites := app.Find("id:members-pending-invites")
	requireSeparateChildren(t, footer, count, invites)
	requireSeparateChildren(t, invites, app.Find("id:members-pending-invites >> text:1 pending invitation"))
	list := app.Find("id:member-list")
	if boundsBottom(list.Bounds()) > footer.Bounds().Origin.Y+0.5 {
		t.Fatalf("list %+v, footer %+v, invitations %+v", list.Bounds(), footer.Bounds(), invites.Bounds())
	}
	requireSeparateChildren(t, list, app.Find("id:member-list >> text:Alice"), app.Find("id:member-list >> text:Bob"))
}

func TestLargeTextSelection(t *testing.T) {
	resetUIScale(t)
	const room = id.RoomID("!room:example.org")
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", FontScale: 2}
	a, app := newMobileFullScreenTestApp(t, env, 320, 740, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "General"}
		for _, eventID := range []id.EventID{"$one", "$two"} {
			s.UpsertMessageLocked(room, &state.Message{RoomID: room, EventID: eventID, Sender: s.Account.UserID, MsgType: "m.text", Body: "Hello"})
		}
	})
	a.selectRoom(room)
	settleMobileFullScreenDialog(t, app)
	a.startMessageSelection(nil, "$one")
	a.toggleMessageSelection("$two")
	a.batchDelete.Set(batchDeleteProgress{done: 1, total: 2})
	app.Settle()
	const header = "id:message-selection-header"
	count := app.Find(header + " >> text:2 selected")
	requireDoubleSizeLine(t, count, 15.5)
	requireSeparateChildren(t, app.Find("id:chat-header"), app.Find(header+" >> label:Cancel Selection"), count, app.Find("id:message-selection-delete-progress"))
	const bar = "id:message-selection-bar"
	copyButton := app.Find(bar + " >> label:Copy")
	requireSeparateChildren(t, app.Find(bar), copyButton, app.Find(bar+" >> label:Generate Image"))
	if b := copyButton.Bounds(); b.Size.Width < 48 || !near(b.Size.Height, uiPt(44)) {
		t.Fatalf("Android copy target: %+v", b)
	}
}
