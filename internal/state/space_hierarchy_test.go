// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	hParent = id.RoomID("!parent:example.org")
	hLobby  = id.RoomID("!lobby:example.org")
	hGuild  = id.RoomID("!guild:example.org")
	hQuest  = id.RoomID("!quest:example.org")
	hAnnex  = id.RoomID("!annex:example.org")
	hVault  = id.RoomID("!vault:example.org")
	hCrypt  = id.RoomID("!crypt:example.org")
	hHall   = id.RoomID("!hall:example.org")
	hWing   = id.RoomID("!wing:example.org")
	hDeep   = id.RoomID("!deep:example.org")
	hArcade = id.RoomID("!arcade:example.org")
)

// hierarchyStore joins Parent, Lobby, Hall, and the rooms Quest, Vault, and
// Deep, which sit below the sub-spaces Guild, Annex, and Wing the user has not
// joined. Arcade is an unjoined sub-space with nothing joined below it.
//
//	Parent
//	├── Lobby
//	├── Guild (not joined)
//	│   ├── Annex (not joined, order a)
//	│   │   ├── Vault
//	│   │   └── Crypt (not joined)
//	│   └── Quest (order b)
//	├── Hall
//	│   └── Wing (not joined)
//	│       └── Deep
//	└── Arcade (not joined)
func hierarchyStore() *state.Store {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[hParent] = &state.Room{ID: hParent, Name: "Parent", IsSpace: true}
		s.Rooms[hHall] = &state.Room{ID: hHall, Name: "Hall", IsSpace: true}
		for _, r := range []struct {
			id   id.RoomID
			name string
		}{{hLobby, "Lobby"}, {hQuest, "Quest"}, {hVault, "Vault"}, {hDeep, "Deep"}} {
			s.Rooms[r.id] = &state.Room{ID: r.id, Name: r.name}
		}
		s.SpaceEdges[hParent] = []id.RoomID{hLobby, hGuild, hHall, hArcade}
		s.SpaceEdges[hHall] = []id.RoomID{hWing}
		s.SpaceHierarchy[hParent] = state.SpaceHierarchy{
			Rooms: []state.SpaceChildRoom{
				{ID: hLobby, Name: "Lobby"},
				{ID: hGuild, Name: "Guild", IsSpace: true},
				{ID: hAnnex, Name: "Annex", IsSpace: true},
				{ID: hVault, Name: "Vault"},
				{ID: hCrypt, Name: "Crypt"},
				{ID: hQuest, Name: "Quest"},
				{ID: hHall, Name: "Hall", IsSpace: true},
				{ID: hWing, Name: "Wing", IsSpace: true},
				{ID: hDeep, Name: "Deep"},
				{ID: hArcade, Name: "Arcade", IsSpace: true},
			},
			Children: map[id.RoomID][]id.RoomID{
				hParent: {hLobby, hGuild, hHall, hArcade},
				hGuild:  {hQuest, hAnnex},
				hAnnex:  {hVault, hCrypt},
				hHall:   {hWing},
				hWing:   {hDeep},
			},
			Orders: map[id.RoomID]map[id.RoomID]string{hGuild: {hAnnex: "a", hQuest: "b"}},
		}
	})
	return st
}

func roomIDs(rooms []*state.Room) []id.RoomID {
	out := make([]id.RoomID, 0, len(rooms))
	for _, r := range rooms {
		out = append(out, r.ID)
	}
	return out
}

// A joined room below a sub-space the user has not joined stays in the space,
// grouped under that sub-space.
func TestRoomGroupsJoinedRoomsBelowUnjoinedSubSpaces(t *testing.T) {
	st := hierarchyStore()

	g := st.RoomGroupsForSpace(hParent, state.RoomFilter{}, state.RoomOrderSpace)
	if got := roomIDs(g.Rooms); !slices.Equal(got, []id.RoomID{hLobby}) {
		t.Fatalf("direct rooms = %v, want [%s]", got, hLobby)
	}
	if len(g.SubSpaces) != 2 {
		t.Fatalf("sub-space groups = %+v, want Guild then Hall", g.SubSpaces)
	}
	guild, hall := g.SubSpaces[0], g.SubSpaces[1]
	if guild.Space.ID != hGuild || guild.Unjoined == nil || guild.Space.Name != "Guild" {
		t.Fatalf("first group = %+v, want unjoined Guild", guild)
	}
	if got := roomIDs(guild.Rooms); !slices.Equal(got, []id.RoomID{hVault, hQuest}) {
		t.Fatalf("Guild rooms = %v, want Annex's Vault before Quest in Guild's order", got)
	}
	if hall.Space.ID != hHall || hall.Unjoined != nil {
		t.Fatalf("second group = %+v, want joined Hall", hall)
	}
	if got := roomIDs(hall.Rooms); !slices.Equal(got, []id.RoomID{hDeep}) {
		t.Fatalf("Hall rooms = %v, want Wing's Deep", got)
	}

	if g := st.RoomGroupsForSpace(hParent, state.RoomFilter{UnreadOnly: true}, state.RoomOrderSpace); len(g.SubSpaces) != 0 {
		t.Fatalf("unread-only groups = %+v, want none", g.SubSpaces)
	}
	ids := st.SpaceRoomIDs(hParent)
	for _, want := range []id.RoomID{hLobby, hQuest, hVault, hDeep} {
		if !slices.Contains(ids, want) {
			t.Fatalf("SpaceRoomIDs = %v, want it to hold %s", ids, want)
		}
	}
	// The hierarchy is fetched only for the selected space, so Home keeps
	// rooms that no joined space lists.
	home := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	if got := roomIDs(home.Rooms); !slices.Contains(got, hQuest) {
		t.Fatalf("Home rooms = %v, want it to keep %s", got, hQuest)
	}
}

// The Not Joined list is a tree: each unjoined room sits below its sub-space,
// and a joined sub-space is listed only to place what is unjoined below it.
func TestRoomGroupsUnjoinedTree(t *testing.T) {
	st := hierarchyStore()
	type row struct {
		id     id.RoomID
		depth  int
		parent bool
	}
	tree := func() []row {
		var out []row
		for _, e := range st.RoomGroupsForSpace(hParent, state.RoomFilter{}, state.RoomOrderSpace).Unjoined {
			out = append(out, row{e.ID, e.Depth, e.Parent})
		}
		return out
	}
	want := []row{{hArcade, 0, false}, {hGuild, 0, false}, {hAnnex, 1, false}, {hCrypt, 2, false}, {hHall, 0, true}, {hWing, 1, false}}
	if got := tree(); !slices.Equal(got, want) {
		t.Fatalf("tree = %v, want %v", got, want)
	}

	st.WithLock(func(s *state.Store) {
		s.Rooms[hWing] = &state.Room{ID: hWing, Name: "Wing", IsSpace: true}
	})
	want = []row{{hArcade, 0, false}, {hGuild, 0, false}, {hAnnex, 1, false}, {hCrypt, 2, false}}
	if got := tree(); !slices.Equal(got, want) {
		t.Fatalf("tree after joining Wing = %v, want Hall dropped with nothing unjoined below it", got)
	}
}

// Joining a room below unjoined sub-spaces joins those sub-spaces first, so
// the room stays where the space lists it.
func TestUnjoinedParentsWithin(t *testing.T) {
	st := hierarchyStore()
	names := func(parents []state.SpaceChildRoom) []id.RoomID {
		var out []id.RoomID
		for _, p := range parents {
			out = append(out, p.ID)
		}
		return out
	}
	if got := names(st.UnjoinedParentsWithin(hParent, hCrypt)); !slices.Equal(got, []id.RoomID{hGuild, hAnnex}) {
		t.Fatalf("parents of Crypt = %v, want Guild then Annex", got)
	}
	if got := names(st.UnjoinedParentsWithin(hParent, hDeep)); !slices.Equal(got, []id.RoomID{hWing}) {
		t.Fatalf("parents of Deep = %v, want Wing below the joined Hall", got)
	}
	if got := st.UnjoinedParentsWithin(hParent, hLobby); got != nil {
		t.Fatalf("parents of Lobby = %v, want none", got)
	}
	if got := st.UnjoinedParentsWithin(hParent, "!elsewhere:example.org"); got != nil {
		t.Fatalf("parents of a room outside the space = %v, want none", got)
	}
	// Hall listing Crypt directly is a path with no unjoined sub-space.
	st.WithLock(func(s *state.Store) {
		s.SpaceEdges[hHall] = append(s.SpaceEdges[hHall], hCrypt)
	})
	if got := st.UnjoinedParentsWithin(hParent, hCrypt); got != nil {
		t.Fatalf("parents of Crypt also in Hall = %v, want none", got)
	}
}
