// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// The default headless font has identical metrics at every weight.
type tallerBoldFont struct{ core.ApproxTextEngine }

func (e tallerBoldFont) Prepare(text *core.AttributedText) core.PreparedText {
	t := *text
	if t.Style.Font.Weight == core.FontWeightBold && t.Style.LineHeight == 0 {
		t.Style.LineHeight = t.Style.Font.Size * 1.5
	}
	return e.ApproxTextEngine.Prepare(&t)
}

func TestSidebarSelectionKeepsRoomPositions(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!chat:example.org"] = &state.Room{
			ID: "!chat:example.org", Name: "Crychic 内测群",
			Preview: state.MessagePreview{Kind: state.PreviewText, SenderName: "Alice", Text: "Hello"},
		}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.Rooms["!news:example.org"] = &state.Room{ID: "!news:example.org", Name: "News", UnreadMessages: 1}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720), nsgotest.TextEngine(tallerBoldFont{}))
	const sidebar = "id:room-sidebar-list >> text:"
	y := func(text string) core.Points { return app.Find(sidebar + text).Bounds().Origin.Y }
	read := app.Find(sidebar + "Lobby").TextStyle.Font.Weight
	unread := app.Find(sidebar + "News").TextStyle.Font.Weight
	if read >= unread {
		t.Fatalf("room title weights: read %v, unread %v", read, unread)
	}
	preview, lobby := y("Hello"), y("Lobby")
	for _, name := range []string{"Crychic 内测群", "Lobby"} {
		app.Press(sidebar + name)
		app.Advance(0)
		if got := y("Hello"); got != preview {
			t.Errorf("after selecting %q, preview Y = %v, want %v", name, got, preview)
		}
		if got := y("Lobby"); got != lobby {
			t.Errorf("after selecting %q, Lobby Y = %v, want %v", name, got, lobby)
		}
	}
}

func TestSidebarGroupsRoomsBySubSpace(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		guild  = id.RoomID("!guild:example.org")
		inner  = id.RoomID("!inner:example.org")
		empty  = id.RoomID("!empty:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent Space", IsSpace: true}
		s.Rooms[empty] = &state.Room{ID: empty, Name: "Empty Wing", IsSpace: true}
		s.Rooms[guild] = &state.Room{ID: guild, Name: "Guild Hall", IsSpace: true}
		s.Rooms[inner] = &state.Room{ID: inner, Name: "Inner Circle", IsSpace: true}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby Chat"}
		s.Rooms["!quest:example.org"] = &state.Room{ID: "!quest:example.org", Name: "Quest Board"}
		s.Rooms["!vault:example.org"] = &state.Room{ID: "!vault:example.org", Name: "Vault Chat"}
		s.SpaceEdges[parent] = []id.RoomID{"!lobby:example.org", guild, empty}
		s.SpaceEdges[guild] = []id.RoomID{"!quest:example.org", inner}
		s.SpaceEdges[inner] = []id.RoomID{"!vault:example.org"}
	})
	a.selectSpace(parent)
	a.selectRoom("!lobby:example.org")
	app.Advance(0)

	for _, text := range []string{"Rooms", "Lobby Chat", "Guild Hall", "Quest Board", "Vault Chat"} {
		if len(app.Query("text:"+text)) == 0 {
			t.Fatalf("expected %q in the sidebar", text)
		}
	}
	if len(app.Query("text:Inner Circle")) != 0 {
		t.Fatal("a second-level sub-space should merge into its first-level group, not get a header")
	}

	app.Press("text:Guild Hall")
	app.Advance(0)
	if len(app.Query("text:Quest Board")) != 0 || len(app.Query("text:Vault Chat")) != 0 {
		t.Fatal("expected the sub-space group rows hidden when collapsed")
	}
	if got := a.accountPrefs().SpaceSection(string(parent)).CollapsedSubSpaces; !slices.Equal(got, []string{string(guild)}) {
		t.Fatalf("CollapsedSubSpaces = %v, want [%s]", got, guild)
	}

	app.Press("text:Guild Hall")
	app.Advance(0)
	if got := a.accountPrefs().SpaceSection(string(parent)).CollapsedSubSpaces; len(app.Query("text:Quest Board")) != 1 || len(got) != 0 {
		t.Fatalf("expected the group expanded again, prefs = %v", got)
	}

	// An empty sub-space keeps its header, which leaves it from the menu.
	app.Find("text:Empty Wing")
	app.RightClick(`text:"Empty Wing"`)
	app.Advance(0)
	app.Find("label:Space Details")
	app.Press("label:Leave Space")
	app.Advance(0)
	if got, ok := modalPayload[id.RoomID](a, "leave-room"); !ok || got != empty {
		t.Fatalf("leave-room = %q, want %q", got, empty)
	}
	app.Find("role:dialog >> text:Leave Space?")
}

func TestSidebarRemoveRoomFromSpace(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		guild  = id.RoomID("!guild:example.org")
		lobby  = id.RoomID("!lobby:example.org")
		quest  = id.RoomID("!quest:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent Space", IsSpace: true}
		s.Rooms[guild] = &state.Room{ID: guild, Name: "Guild Hall", IsSpace: true}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby Chat"}
		s.Rooms[quest] = &state.Room{ID: quest, Name: "Quest Board"}
		s.SpaceEdges[parent] = []id.RoomID{lobby, guild}
		s.SpaceEdges[guild] = []id.RoomID{quest}
	})
	a.canEditSpaceChildrenHook = func(spaceID id.RoomID) bool { return spaceID == parent }
	a.canRevokeSpaceMembersHook = func(roomID, spaceID id.RoomID) bool { return roomID == lobby && spaceID == parent }
	type removal struct {
		space, child id.RoomID
		revoke       bool
	}
	removed := make(chan removal, 1)
	a.removeSpaceChildHook = func(_ context.Context, spaceID, childID id.RoomID, revokeMembers bool) error {
		removed <- removal{spaceID, childID, revokeMembers}
		if revokeMembers {
			return errors.Join(matrix.ErrSpaceMembersStillAdmitted, errors.New("refused"))
		}
		return nil
	}
	a.selectSpace(parent)
	app.Advance(0)

	// Guild Hall's rooms are not the user's to remove.
	app.RightClick(`text:"Quest Board"`)
	app.Advance(0)
	app.Find("label:Room Details")
	app.Press("label:Organize")
	app.Advance(0)
	if app.Exists("label:Remove from Guild Hall") || app.Exists("label:Remove from Parent Space") {
		t.Fatal("expected no remove item without permission in the listing space")
	}
	app.Key("escape")
	app.Advance(0)
	app.Key("escape")
	app.Advance(0)

	// Removing asks first, and offers to require invites where the room
	// admits the space's members.
	app.RightClick(`text:"Lobby Chat"`)
	app.Advance(0)
	app.Press("label:Organize")
	app.Advance(0)
	app.Press("label:Remove from Parent Space")
	app.Advance(0)
	app.Find("role:dialog >> text:Lobby Chat will no longer be listed in Parent Space.")
	app.Press("label:Require Invites for Space Members")
	app.Press(`role:dialog >> text:"Remove"`)
	if got := <-removed; got != (removal{parent, lobby, true}) {
		t.Fatalf("removed %+v", got)
	}
	waitUntil(t, app, "toast", func() bool {
		return app.Exists("text:Removed Lobby Chat, but members of Parent Space can still join it")
	})
	if a.hasModal("remove-space-child") {
		t.Fatal("dialog still open")
	}

	app.RightClick(`text:"Guild Hall"`)
	app.Advance(0)
	app.Press("label:Remove from Parent Space")
	app.Advance(0)
	if app.Exists("label:Require Invites for Space Members") {
		t.Fatal("offered to require invites for a room that admits no space members")
	}
	app.Press(`role:dialog >> text:"Remove"`)
	if got := <-removed; got != (removal{parent, guild, false}) {
		t.Fatalf("removed %+v", got)
	}
}

// A joined room below a sub-space the user has not joined is listed under that
// sub-space, whose header offers to join it.
func TestSidebarUnjoinedSubSpaceGroup(t *testing.T) {
	const (
		spaceID = id.RoomID("!community:example.org")
		guild   = id.RoomID("!guild:example.org")
		quest   = id.RoomID("!quest:example.org")
		tower   = id.RoomID("!tower:example.org")
		attic   = id.RoomID("!attic:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[spaceID] = &state.Room{ID: spaceID, Name: "Community", IsSpace: true}
		s.Rooms[tower] = &state.Room{ID: tower, Name: "Tower", IsSpace: true}
		s.Rooms[quest] = &state.Room{ID: quest, Name: "Quest Log"}
		s.SpaceEdges[spaceID] = []id.RoomID{guild, tower}
		s.SpaceEdges[tower] = []id.RoomID{attic}
		s.SpaceHierarchy[spaceID] = state.SpaceHierarchy{
			Rooms: []state.SpaceChildRoom{
				{ID: guild, Name: "Guild Hall", IsSpace: true, Via: []string{"example.org"}},
				{ID: quest, Name: "Quest Log"},
				{ID: tower, Name: "Tower", IsSpace: true},
				{ID: attic, Name: "Attic"},
			},
			Children: map[id.RoomID][]id.RoomID{spaceID: {guild, tower}, guild: {quest}, tower: {attic}},
		}
	})
	a.selectSpace(spaceID)
	app.Advance(0)

	app.Find("id:room-sidebar-list >> text:Guild Hall")
	app.Find("id:room-sidebar-list >> text:Quest Log")
	app.Press("id:room-sidebar-list >> label:Join")
	app.Advance(0)
	app.Find("id:room-sidebar-list >> text:Quest Log")

	app.Press("id:room-sidebar-list >> text:Guild Hall")
	app.Advance(0)
	if app.Exists("id:room-sidebar-list >> text:Quest Log") {
		t.Fatal("expected the unjoined sub-space group to fold")
	}

	app.RightClick(`id:room-sidebar-list >> text:"Guild Hall"`)
	app.Advance(0)
	app.Find("label:Space Details")
	if app.Exists("label:Leave Space") {
		t.Fatal("an unjoined sub-space offers Leave Space")
	}
	app.Key("escape")
	app.Advance(0)

	// Not Joined names the joined sub-space above an unjoined room, and the
	// name opens that sub-space.
	app.Press("text:Not Joined")
	app.Advance(0)
	parentRow, child := app.Find("label:Tower").Bounds(), app.Find("text:Attic").Bounds()
	if child.Origin.Y <= parentRow.Origin.Y || child.Origin.X <= parentRow.Origin.X {
		t.Fatalf("Attic at %v, want it below and indented from Tower at %v", child.Origin, parentRow.Origin)
	}
	app.Press("label:Tower")
	app.Advance(0)
	if got := a.detailsRoom.Get(); got != tower {
		t.Fatalf("details room = %s, want %s", got, tower)
	}
}

func TestSidebarUnjoinedSpaceRooms(t *testing.T) {
	const (
		spaceID    = id.RoomID("!community:example.org")
		joinedID   = id.RoomID("!general:example.org")
		unjoinedID = id.RoomID("!offtopic:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[spaceID] = &state.Room{ID: spaceID, Name: "Community", IsSpace: true}
		s.Rooms[joinedID] = &state.Room{ID: joinedID, Name: "General"}
		s.SpaceEdges[spaceID] = []id.RoomID{joinedID, unjoinedID, "!guild:example.org"}
		s.SpaceHierarchy[spaceID] = state.SpaceHierarchy{Children: map[id.RoomID][]id.RoomID{"!guild:example.org": {"!armory:example.org"}}, Rooms: []state.SpaceChildRoom{
			{ID: joinedID, Name: "General", Abbr: "GE"},
			{
				ID:             unjoinedID,
				CanonicalAlias: "#offtopic:example.org",
				Name:           "Off-Topic",
				Abbr:           "OT",
				Topic:          "Random chat",
				Via:            []string{"example.org"},
			},
			{ID: "!guild:example.org", Name: "Guild Hall", Abbr: "GH", IsSpace: true, Via: []string{"example.org"}},
			{ID: "!armory:example.org", Name: "Armory", Abbr: "AR", Via: []string{"example.org"}},
		}}
	})
	a.selectSpace(spaceID)
	app.Advance(0)

	app.Find("text:Not Joined")
	if app.Exists("text:Off-Topic") {
		t.Fatal("expected Not Joined section collapsed by default")
	}

	// Unfolding reveals unjoined rows and is saved; folding hides them again.
	app.Press("text:Not Joined")
	app.Advance(0)
	app.Find("text:Off-Topic")
	if !a.accountPrefs().SpaceSection(string(spaceID)).NotJoinedExpanded {
		t.Fatal("expected the unfolded Not Joined section saved for space")
	}
	app.Press("text:Not Joined")
	app.Advance(0)
	if app.Exists("text:Off-Topic") {
		t.Fatal("expected unjoined room hidden when Not Joined is collapsed")
	}
	app.Press("text:Not Joined")
	app.Advance(0)
	app.Find("text:Off-Topic")

	// Right-clicking exposes Open Room, Copy Address, and Copy Room ID.
	app.RightClick(`text:"Off-Topic"`)
	app.Advance(0)
	app.Find("label:Open Room")
	app.Find("label:Copy Address")
	app.Find("label:Copy Room ID")
	app.Key("escape")
	app.Advance(0)

	// The title opens details without leaving the preview.
	app.Press("text:Off-Topic")
	app.Advance(0)
	d := requireRoomPreview(t, a, unjoinedID)
	app.Find("id:preview-room-banner >> text:Join")
	app.Press("label:Room details")
	app.Advance(0)
	if d.JoinTarget != "#offtopic:example.org" {
		t.Fatalf("details.JoinTarget = %q, want #offtopic:example.org", d.JoinTarget)
	}
	if !slices.Equal(d.JoinVia, []string{"example.org"}) {
		t.Fatalf("details.JoinVia = %v, want [example.org]", d.JoinVia)
	}
	app.Find("role:dialog >> text:Random chat")
	if app.Exists("role:dialog >> text:Leave Room") {
		t.Fatal("unjoined details card should not show Leave Room")
	}
	app.Find("role:dialog >> text:Join")
	app.Key("escape")
	app.Advance(0)

	// An unjoined sub-space is listed too, with its rooms indented below it,
	// and opens as a space.
	guild, armory := app.Find("text:Guild Hall").Bounds(), app.Find("text:Armory").Bounds()
	if armory.Origin.Y <= guild.Origin.Y || armory.Origin.X <= guild.Origin.X {
		t.Fatalf("Armory at %v, want it below and indented from Guild Hall at %v", armory.Origin, guild.Origin)
	}
	app.RightClick(`text:"Guild Hall"`)
	app.Advance(0)
	app.Find("label:Open Space")
	app.Find("label:Copy Space ID")
	app.Key("escape")
	app.Advance(0)
	app.Press("text:Guild Hall")
	app.Advance(0)
	if d := a.detailsData.Get(); d == nil || !d.Unjoined || !d.IsSpace || d.ID != "!guild:example.org" {
		t.Fatalf("expected unjoined space details, got %+v", d)
	}
}

func TestSelectSpaceKeepsOpenRoom(t *testing.T) {
	const (
		space = id.RoomID("!space:example.org")
		lobby = id.RoomID("!lobby:example.org")
		other = id.RoomID("!other:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.SpaceEdges[space] = []id.RoomID{lobby}
	})
	a.selectRoom(other)
	app.Advance(0)

	a.selectSpace(space)
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != other {
		t.Fatalf("selectedRoom = %q after switching space, want %q", got, other)
	}
}

func TestStartupOpensNoRoom(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	a.NotifyStateChanged()
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("selectedRoom = %q at startup, want none", got)
	}
}

func TestHomeListOptions(t *testing.T) {
	const space = id.RoomID("!space:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.Rooms["!loner:example.org"] = &state.Room{ID: "!loner:example.org", Name: "Loner"}
		s.SpaceEdges[space] = []id.RoomID{"!lobby:example.org"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)

	// Home is one list without a Rooms header and includes space rooms.
	if app.Exists("text:Rooms") {
		t.Fatal("Home should not show a Rooms header")
	}
	app.Find("text:Lobby")

	app.Press("id:sidebar-view")
	app.Advance(0)
	app.Press("text:Sort by name")
	app.Advance(0)
	if got := a.accountPrefs().Get().RoomSort; got != config.RoomSortName {
		t.Fatalf("RoomSort = %q, want %q", got, config.RoomSortName)
	}

	app.Press("id:sidebar-filter-space-rooms")
	app.Advance(0)
	if !a.accountPrefs().Get().HomeHideSpaceRooms {
		t.Fatal("expected HomeHideSpaceRooms set")
	}
	// The matrix service applies the preference to the store.
	st.SetHomeHidesSpaceRooms(true)
	a.NotifyStateChanged()
	app.Advance(0)
	if app.Exists("text:Lobby") {
		t.Fatal("space room should leave Home")
	}
	app.Find("text:Loner")

	// Other spaces keep the Rooms header and hide the Home-only pills.
	a.selectSpace(space)
	app.Advance(0)
	app.Find("text:Rooms")
	if app.Exists("id:sidebar-filter-space-rooms") {
		t.Fatal("Outer Space filter pill should only show in Home")
	}
	app.Press("id:sidebar-filter-unread")
	app.Advance(0)
	if !a.roomFilter.Get().UnreadOnly {
		t.Fatal("expected the unread filter on")
	}
}

func TestHomeTimelineDividerAfterFavourites(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)
	if app.Exists("id:home-timeline-divider") {
		t.Fatal("divider needs a section above the timeline")
	}

	st.WithLock(func(s *state.Store) {
		s.Rooms["!fav:example.org"] = &state.Room{ID: "!fav:example.org", Name: "Fav", Tags: event.Tags{event.RoomTagFavourite: {}}}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Find("id:home-timeline-divider")
	// Favourites are pinned rows without a header to collapse.
	if app.Exists("text:Favourites") {
		t.Fatal("favourites should have no section header")
	}
	app.Find("text:Fav")
}

func TestSidebarUserTagSection(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.Rooms["!desk:example.org"] = &state.Room{ID: "!desk:example.org", Name: "Desk", Tags: event.Tags{"u.work": {}}}
		s.RebuildSpacesLocked()
	})
	prefs := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefs, st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)
	app.Find("text:Desk")
	app.Find("id:home-timeline-divider")

	app.Press("text:work")
	app.Advance(0)
	if app.Exists("text:Desk") {
		t.Fatal("collapsed tag section still lists its rooms")
	}
	if got := a.accountPrefs().SpaceSection(string(state.SpaceIDHome)).CollapsedTags; !slices.Equal(got, []string{"u.work"}) {
		t.Fatalf("CollapsedTags = %v", got)
	}
}

func TestSidebarSectionCollapseScopedPerSpace(t *testing.T) {
	const (
		spaceA   = id.RoomID("!spaceA:example.org")
		spaceB   = id.RoomID("!spaceB:example.org")
		roomA    = id.RoomID("!roomA:example.org")
		roomB    = id.RoomID("!roomB:example.org")
		lowA     = id.RoomID("!lowA:example.org")
		lowB     = id.RoomID("!lowB:example.org")
		unjoinA  = id.RoomID("!unjoinA:example.org")
		unjoinB  = id.RoomID("!unjoinB:example.org")
		tagRoomA = id.RoomID("!tagA:example.org")
		tagRoomB = id.RoomID("!tagB:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[spaceA] = &state.Room{ID: spaceA, Name: "Alpha", IsSpace: true}
		s.Rooms[spaceB] = &state.Room{ID: spaceB, Name: "Beta", IsSpace: true}
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Alpha Chat"}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Beta Chat"}
		s.Rooms[lowA] = &state.Room{ID: lowA, Name: "Alpha Quiet", Tags: event.Tags{event.RoomTagLowPriority: {}}}
		s.Rooms[lowB] = &state.Room{ID: lowB, Name: "Beta Quiet", Tags: event.Tags{event.RoomTagLowPriority: {}}}
		s.Rooms[tagRoomA] = &state.Room{ID: tagRoomA, Name: "Alpha Work", Tags: event.Tags{"u.work": {}}}
		s.Rooms[tagRoomB] = &state.Room{ID: tagRoomB, Name: "Beta Work", Tags: event.Tags{"u.work": {}}}
		s.SpaceEdges[spaceA] = []id.RoomID{roomA, lowA, tagRoomA, unjoinA}
		s.SpaceEdges[spaceB] = []id.RoomID{roomB, lowB, tagRoomB, unjoinB}
		s.SpaceHierarchy[spaceA] = state.SpaceHierarchy{Rooms: []state.SpaceChildRoom{{ID: unjoinA, Name: "Alpha Unjoined"}}}
		s.SpaceHierarchy[spaceB] = state.SpaceHierarchy{Rooms: []state.SpaceChildRoom{{ID: unjoinB, Name: "Beta Unjoined"}}}
		s.RebuildSpacesLocked()
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))

	// In Space A: collapse Rooms, Low Priority, and tag "work"; expand Not Joined.
	a.selectSpace(spaceA)
	app.Advance(0)
	app.Find("text:Alpha Chat")
	app.Find("text:Alpha Quiet")
	app.Find("text:Alpha Work")
	if app.Exists("text:Alpha Unjoined") {
		t.Fatal("Not Joined should start collapsed in Space A")
	}

	app.Press("text:Rooms")
	app.Press("text:Low Priority")
	app.Press("text:work")
	app.Press("text:Not Joined")
	app.Advance(0)

	if app.Exists("text:Alpha Chat") || app.Exists("text:Alpha Quiet") || app.Exists("text:Alpha Work") {
		t.Fatal("expected Rooms, Low Priority, and work tag collapsed in Space A")
	}
	app.Find("text:Alpha Unjoined")

	// Switch to Space B: every section must still have its independent default state.
	a.selectSpace(spaceB)
	app.Advance(0)
	app.Find("text:Beta Chat")
	app.Find("text:Beta Quiet")
	app.Find("text:Beta Work")
	if app.Exists("text:Beta Unjoined") {
		t.Fatal("expanding Not Joined in Space A must not expand Not Joined in Space B")
	}

	// Switch back to Space A: Space A's saved collapse/expand state must persist.
	a.selectSpace(spaceA)
	app.Advance(0)
	if app.Exists("text:Alpha Chat") || app.Exists("text:Alpha Quiet") || app.Exists("text:Alpha Work") {
		t.Fatal("Space A collapsed sections should remain collapsed on return")
	}
	app.Find("text:Alpha Unjoined")
}

func TestLeaveOpenRoom(t *testing.T) {
	const lobby = id.RoomID("!lobby:example.org")
	newApp := func(w core.Points) (*App, *nsgotest.App) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.LoggedIn = true
			s.Account.Verified = true
			s.Account.UserID = "@me:example.org"
			s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
			s.RebuildSpacesLocked()
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(w, 720))
		app.Advance(0)
		return a, app
	}

	t.Run("blank sidebar space keeps the room open", func(t *testing.T) {
		a, app := newApp(1200)
		app.Press("text:Lobby")
		app.Advance(0)
		if a.selectedRoom.Get() != lobby {
			t.Fatalf("pressing the row should open it, got %q", a.selectedRoom.Get())
		}
		list := app.Find("id:room-sidebar-list")
		blank := core.Point{X: list.Frame.Size.Width / 2, Y: list.Frame.Size.Height - 20}
		app.MouseDownAt("id:room-sidebar-list", blank, core.MouseButtonLeft)
		app.MouseUpAt("id:room-sidebar-list", blank, core.MouseButtonLeft)
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != lobby {
			t.Fatalf("selectedRoom = %q after pressing blank space, want %q kept open", got, lobby)
		}
	})

	t.Run("hides and restores right sidebar", func(t *testing.T) {
		a, app := newApp(1200)
		for _, pane := range []string{"members", "attachments", "threads", emojiRightPane} {
			a.selectRoom(lobby)
			app.Advance(0)
			a.openRightPane(pane)
			app.Advance(0)
			if !a.rightSidebarOpen() || !a.isRightPaneActive(pane) {
				t.Fatalf("%s pane did not open", pane)
			}

			a.deselectRoom()
			app.Advance(0)
			if a.rightPane.Get() != pane || a.rightSidebarOpen() {
				t.Fatalf("%s pane: stored=%q visible=%v after leaving room, want hidden and remembered", pane, a.rightPane.Get(), a.rightSidebarOpen())
			}

			a.selectRoom(lobby)
			app.Advance(0)
			if !a.rightSidebarOpen() || !a.isRightPaneActive(pane) {
				t.Fatalf("%s pane was not restored after reopening the room", pane)
			}
		}

		// Closing the pane explicitly clears what a later room would restore.
		a.toggleRightPane(emojiRightPane)
		app.Advance(0)
		a.deselectRoom()
		a.selectRoom(lobby)
		app.Advance(0)
		if a.rightSidebarOpen() {
			t.Fatal("explicitly closed pane was restored after reopening the room")
		}
	})

	t.Run("escape", func(t *testing.T) {
		a, app := newApp(1200)
		a.selectRoom(lobby)
		app.Advance(0)
		app.Focus(composerEditorSel)
		a.composer.setText("draft")
		a.composer.replyTo.Set(&state.ReplyRef{EventID: "$m"})
		app.Advance(0)

		// Escape cancels the reply first, then leaves the room.
		app.Key("escape")
		app.Advance(0)
		if a.composer.replyTo.Get() != nil || a.selectedRoom.Get() != lobby {
			t.Fatalf("first escape: reply=%v room=%q, want reply cancelled in the room", a.composer.replyTo.Get(), a.selectedRoom.Get())
		}
		app.Key("escape")
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != "" {
			t.Fatalf("selectedRoom = %q after escape, want none", got)
		}
		a.selectRoom(lobby)
		app.Advance(0)
		if got := a.composer.markdown(); got != "draft" {
			t.Fatalf("draft = %q after reopening, want kept", got)
		}
	})

	t.Run("mobile back", func(t *testing.T) {
		a, app := newApp(480)
		a.selectRoom(lobby)
		app.Advance(0)
		app.Press("label:Back to rooms")
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != "" {
			t.Fatalf("selectedRoom = %q after back, want none", got)
		}
	})
}

func TestSidebarSortMenu(t *testing.T) {
	for _, os := range []core.OS{core.OSMacOS, core.OSWindows, core.OSAndroid, core.OSIOS} {
		t.Run(string(os), func(t *testing.T) {
			env := core.Environment{OS: os, Locale: "en-US"}
			a, app := newMobileFullScreenTestApp(t, env, 1100, 740, nil)
			const trigger = "id:sidebar-view"
			app.Press(trigger)
			app.Advance(motionPopover)
			if len(app.PopupMenu) != 0 || !app.Find("role:menuitemradio Sort by activity").Props.Checked {
				t.Fatal("expected the Adw menu with activity selected")
			}
			app.Press("role:menuitemradio Sort by name")
			app.Advance(motionPopover)
			if got := a.accountPrefs().Get().RoomSort; got != config.RoomSortName {
				t.Fatalf("room sort = %q, want name", got)
			}
			a.setLanguage("zh-Hans")
			app.Settle()
			app.Press(trigger)
			app.Advance(motionPopover)
			if !app.Find("role:menuitemradio 按名称排序").Props.Checked {
				t.Fatal("Adw menu lost the sort selection")
			}
		})
	}
}

func TestAndroidRoomFilterBackground(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 360, 740, nil)
	const chip = "id:sidebar-filter-unread"
	p := a.roles()
	for i, want := range []core.Color{p.Fill, p.Selection, p.Fill} {
		if i > 0 {
			app.Press(chip)
			app.Settle()
		}
		if got := app.Find(chip).Style.Background; got != want {
			t.Fatalf("filter background after %d presses = %v, want %v", i, got, want)
		}
	}
}

func TestViewChipsShowAndClearFilters(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)
	pickSort := func(label string) {
		t.Helper()
		app.Press("id:sidebar-view")
		app.Advance(0)
		app.Press("text:" + label)
		app.Advance(0)
	}

	// Header search button opens global search; filter pills are visible above the room list.
	app.Find("id:sidebar-search")
	for _, id := range []string{"unread", "mentions", "muted", "groups", "space-rooms"} {
		app.Find("id:sidebar-filter-" + id)
	}

	pickSort("Sort by name")
	if a.roomSort.Get() != config.RoomSortName {
		t.Fatalf("RoomSort = %q, want %q", a.roomSort.Get(), config.RoomSortName)
	}

	app.Press("id:sidebar-filter-unread")
	app.Advance(0)
	app.Press("id:sidebar-filter-groups")
	app.Advance(0)
	if got := a.accountPrefs().Get().RoomFilter; !got.UnreadOnly || got.Kind != config.RoomKindGroup {
		t.Fatalf("saved RoomFilter = %+v", got)
	}

	// Pressing an active filter pill clears it.
	app.Press("id:sidebar-filter-groups")
	app.Advance(0)
	if a.roomFilter.Get().Kind != config.RoomKindAll {
		t.Fatal("pressing Groups pill again should restore all rooms")
	}

	// Dragging a selected filter chip keeps its selection background after drop.
	selectedBg := app.Find("id:sidebar-filter-unread").Style.Background
	if idle := app.Find("id:sidebar-filter-muted").Style.Background; idle != core.Transparent || idle == selectedBg {
		t.Fatalf("filter backgrounds: idle %v, selected %v", idle, selectedBg)
	}
	headerDrag(app, "id:sidebar-filter-unread", "id:sidebar-filter-muted")
	if got := app.Find("id:sidebar-filter-unread").Style.Background; got != selectedBg {
		t.Fatalf("selected unread chip background after drag = %v, want %v", got, selectedBg)
	}
	headerDrag(app, "id:sidebar-filter-unread", "id:sidebar-filter-mentions")

	// Dragging a filter chip reorders the strip and persists RoomFilterOrder.
	headerDrag(app, "id:sidebar-filter-mentions", "id:sidebar-filter-unread")
	wantOrder := []string{"mentions", "unread", "muted", "groups", "space-rooms"}
	if got := a.accountPrefs().Get().RoomFilterOrder; !slices.Equal(got, wantOrder) {
		t.Fatalf("saved RoomFilterOrder = %v, want %v", got, wantOrder)
	}
	if app.Find("id:sidebar-filter-mentions").WindowFrame().Origin.X >= app.Find("id:sidebar-filter-unread").WindowFrame().Origin.X {
		t.Fatal("expected Mentions chip to move left of Unread after drag")
	}

	// Home-only filter pills hide outside Home while global filter pills remain.
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if app.Exists("id:sidebar-filter-groups") || app.Exists("id:sidebar-filter-space-rooms") {
		t.Fatal("Home-only filter pills should hide outside Home")
	}
	app.Find("id:sidebar-filter-unread")
}

func TestSidebarMoveRoomInSpace(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		first  = id.RoomID("!first:example.org")
		second = id.RoomID("!second:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent Space", IsSpace: true}
		s.Rooms[first] = &state.Room{ID: first, Name: "First Room"}
		s.Rooms[second] = &state.Room{ID: second, Name: "Second Room"}
		s.SpaceEdges[parent] = []id.RoomID{first, second}
		s.SpaceChildOrders[parent] = map[id.RoomID]string{first: "a", second: "b"}
	})
	a.canEditSpaceChildrenHook = func(spaceID id.RoomID) bool { return spaceID == parent }
	moved := make(chan int, 1)
	a.moveSpaceChildHook = func(_ context.Context, spaceID, childID id.RoomID, delta int) error {
		if spaceID != parent || childID != first {
			t.Errorf("moved %s in %s", childID, spaceID)
		}
		moved <- delta
		return nil
	}
	a.selectSpace(parent)
	app.Advance(0)

	// Moving follows only the space's order.
	app.RightClick(`text:"First Room"`)
	app.Advance(0)
	app.Press("label:Organize")
	app.Advance(0)
	app.Find("label:Remove from Parent Space")
	if app.Exists("label:Move Down") {
		t.Fatal("Move Down offered while sorting by activity")
	}
	app.Key("escape")
	app.Advance(0)
	app.Key("escape")
	app.Advance(0)

	a.setRoomSort(config.RoomSortSpace)
	app.Advance(0)
	app.RightClick(`text:"First Room"`)
	app.Advance(0)
	app.Press("label:Organize")
	app.Advance(0)
	if app.Exists("label:Move Up") {
		t.Fatal("Move Up offered for the first room")
	}
	app.Press("label:Move Down")
	if got := <-moved; got != 1 {
		t.Fatalf("delta = %d, want 1", got)
	}
}

func TestSidebarCollapseSpaceRailPersists(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms["!r:example.org"] = &state.Room{ID: "!r:example.org", Name: "General", Abbr: "G"}
		s.Rooms["!sp:example.org"] = &state.Room{ID: "!sp:example.org", Name: "Team", Abbr: "T", IsSpace: true}
		s.RebuildSpacesLocked()
	})
	prefsDir := t.TempDir()
	prefs := configtest.PrefsStore(t, prefsDir, config.DefaultPreferences())

	a := NewApp(config.Dirs{}, prefs, st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720))
	app.Settle()

	toggle := app.Find("id:sidebar-toggle-rail")
	homeTitle := app.Find("text:Home")
	if toggle.WindowFrame().Origin.X >= homeTitle.WindowFrame().Origin.X {
		t.Fatalf("expected toggle button (x=%.1f) to the left of Home (x=%.1f)", toggle.WindowFrame().Origin.X, homeTitle.WindowFrame().Origin.X)
	}
	if w := app.Find("id:space-rail-container").Frame.Size.Width; w != spaceRailWidth {
		t.Fatalf("initial space rail width = %.1f, want %.1f", w, spaceRailWidth)
	}
	initialRoomW := app.Find("id:room-sidebar-list").Frame.Size.Width
	initialChatX := app.Find("id:chat-timeline-scroll").WindowFrame().Origin.X
	if got := toggle.Style.Background; got != core.Transparent {
		t.Fatalf("uncollapsed toggle background = %v, want transparent", got)
	}

	// Matrix spaces hide the rail toggle while uncollapsed; Home and DMs show it.
	a.selectSpace("!sp:example.org")
	app.Settle()
	if app.Exists("id:sidebar-toggle-rail") {
		t.Fatal("expected space rail toggle to be hidden on a Matrix space while uncollapsed")
	}
	a.selectSpace(state.SpaceIDDMs)
	app.Settle()
	app.Find("id:sidebar-toggle-rail")
	a.selectSpace(state.SpaceIDHome)
	app.Settle()

	// Collapsing hides the rail, expands the room list leftward without moving
	// the chat pane, selects the toggle button, and persists.
	app.Press("id:sidebar-toggle-rail")
	app.Advance(300 * time.Millisecond)
	if app.Exists("id:space-rail-container") {
		t.Fatal("expected space rail to be hidden when collapsed")
	}
	collapsedList := app.Find("id:room-sidebar-list")
	if x := collapsedList.WindowFrame().Origin.X; x != 0 {
		t.Fatalf("collapsed room sidebar X = %.1f, want 0", x)
	}
	if gotW, wantW := collapsedList.Frame.Size.Width, initialRoomW+spaceRailWidth; gotW != wantW {
		t.Fatalf("collapsed room sidebar width = %.1f, want %.1f", gotW, wantW)
	}
	if chatX := app.Find("id:chat-timeline-scroll").WindowFrame().Origin.X; chatX != initialChatX {
		t.Fatalf("chat pane shifted from X=%.1f to X=%.1f on space rail collapse", initialChatX, chatX)
	}
	if got := app.Find("id:sidebar-toggle-rail").Style.Background; got != a.roles().Active {
		t.Fatalf("collapsed toggle background = %v, want %v", got, a.roles().Active)
	}
	if !prefs.Get().SpaceRailCollapsed {
		t.Fatal("expected SpaceRailCollapsed to be persisted as true")
	}

	// A fresh App loaded from the same prefs starts collapsed with the button selected.
	prefs.Flush()
	reloaded := configtest.PrefsStore(t, prefsDir, configtest.LoadPreferences(t, prefsDir))
	a2 := NewApp(config.Dirs{}, reloaded, st)
	app2 := nsgotest.Start(t, a2.Root, nsgotest.Size(1100, 720))
	app2.Settle()
	if app2.Exists("id:space-rail-container") {
		t.Fatal("expected reloaded space rail to start hidden")
	}
	if x := app2.Find("id:room-sidebar-list").WindowFrame().Origin.X; x != 0 {
		t.Fatalf("reloaded collapsed room sidebar X = %.1f, want 0", x)
	}
	if got := app2.Find("id:sidebar-toggle-rail").Style.Background; got != a2.roles().Active {
		t.Fatalf("reloaded collapsed toggle background = %v, want %v", got, a2.roles().Active)
	}
}

func TestSidebarRoomContextMenuSubmenus(t *testing.T) {
	const room = id.RoomID("!lobby:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{
			ID:          room,
			Name:        "Lobby",
			NotifyLevel: state.RoomNotifyDefault,
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	setLevel := make(chan state.RoomNotifyLevel, 1)
	a.setRoomNotifyLevelFn = func(_ context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error {
		if roomID != room {
			t.Errorf("roomID = %s, want %s", roomID, room)
		}
		st.WithLock(func(s *state.Store) { s.Rooms[room].NotifyLevel = level })
		a.NotifyStateChanged()
		setLevel <- level
		return nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720))
	app.Settle()

	// Top-level menu is compact with Notifications, Organize, and More submenus.
	app.RightClick(`text:"Lobby"`)
	app.Settle()
	for _, want := range []string{"Mark as Unread", "Set Favorite", "Notifications", "Room Details", "Organize", "More", "Leave Room"} {
		app.Find("label:" + want)
	}
	for _, folded := range []string{"Default", "All Messages", "Mentions & Keywords", "Mute", "Low Priority", "Tags…", "Copy Room ID", "Report Room"} {
		if app.Exists("label:" + folded) {
			t.Fatalf("%q should be folded into a submenu", folded)
		}
	}

	// Dynamic icon choice helper reflects the room's current level.
	if got := a.currentRoomNotifyChoice(room).level; got != state.RoomNotifyDefault {
		t.Fatalf("initial notify choice = %v, want default", got)
	}

	// Selecting Mute from the Notifications submenu updates the room level.
	app.Press("label:Notifications")
	app.Settle()
	app.Find("label:Default")
	app.Find("label:All Messages")
	app.Find("label:Mentions & Keywords")
	app.Press("label:Mute")
	app.Settle()
	if got := <-setLevel; got != state.RoomNotifyMute {
		t.Fatalf("set level = %v, want mute", got)
	}
	waitUntil(t, app, "mute choice reflected", func() bool {
		return a.currentRoomNotifyChoice(room).level == state.RoomNotifyMute
	})

	// More submenu exposes Copy Room ID and Report Room.
	app.RightClick(`text:"Lobby"`)
	app.Settle()
	app.Press("label:More")
	app.Settle()
	app.Find("label:Copy Room ID")
	app.Find("label:Report Room")
}
