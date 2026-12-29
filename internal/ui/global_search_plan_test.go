// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// Existing palette fixtures supply both the query and its results.
func paletteRows(in paletteInput) []paletteRow { return in.plan().rows(in) }

func useServerMessageSearch(blocks []paletteBlock, text string) bool {
	return paletteInput{blocks: blocks, text: text}.plan().serverEligible()
}

// Keep the bridge fixtures exercising the service's merge functions.
var (
	mergeDirectoryRooms = matrix.MergeDirectoryRooms
	mergeDirectoryUsers = matrix.MergeDirectoryUsers
)

func TestSearchPlanCommandsSkipLocalCollection(t *testing.T) {
	for _, blocks := range [][]paletteBlock{nil, {{kind: paletteBlockSpace, roomID: "!space:example.org"}}} {
		plan := paletteInput{mode: paletteCommands, blocks: blocks, text: "!room:example.org"}.plan()
		if !plan.commands || plan.settings != (len(blocks) == 0) || plan.rooms || plan.members || plan.messages || plan.public || plan.people || plan.target != nil {
			t.Fatalf("command sources: %+v", plan)
		}
		plan.collectLocal(nil, messageScope{}, &paletteInput{})
		if plan.allowsPrefix(paletteRooms) || plan.allowsPrefix(palettePeople) || plan.allowsPrefix(paletteCommands) {
			t.Fatal("command text must not switch prefixes")
		}
	}
}

func TestSearchPlanScopes(t *testing.T) {
	space := paletteBlock{kind: paletteBlockSpace, roomID: "!space:example.org"}
	room := paletteBlock{kind: paletteBlockRoom, roomID: "!room:example.org", isPublic: true}
	user := paletteBlock{kind: paletteBlockUser, userID: "@alice:example.org"}
	for _, tc := range []struct {
		name                     string
		blocks                   []paletteBlock
		text                     string
		rooms, members, messages bool
	}{
		{"recent", nil, "  ", true, false, false},
		{"open query", nil, "alice", true, true, false},
		{"space", []paletteBlock{space}, "", true, false, false},
		{"room", []paletteBlock{room}, "", false, true, false},
		{"space and room", []paletteBlock{space, room}, " hi ", false, true, true},
		{"sender", []paletteBlock{user}, "", true, false, true},
		{"sender in space", []paletteBlock{space, user}, "", true, false, true},
		{"sender in room", []paletteBlock{user, room}, " ", false, false, true},
		{"room and sender", []paletteBlock{room, user}, "hi", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := paletteInput{blocks: tc.blocks, text: tc.text}.plan()
			if p.rooms != tc.rooms || p.members != tc.members || p.messages != tc.messages {
				t.Fatalf("sources: %+v", p)
			}
			if p.room != "" {
				scope := p.scope(nil)
				if !scope.filtered || !slices.Equal(scope.rooms, []id.RoomID{room.roomID}) {
					t.Fatalf("room should override space: %+v", scope)
				}
			}
			if p.allowsPrefix(paletteRooms) != (p.room == "") || p.allowsPrefix(palettePeople) != (p.sender == "") {
				t.Fatalf("unexpected prefixes: %+v", p)
			}
		})
	}
}

func TestSearchPlanCommitTargets(t *testing.T) {
	space := paletteBlock{kind: paletteBlockSpace, roomID: "!space:example.org"}
	plan := paletteInput{mode: paletteRooms, blocks: []paletteBlock{space}}.plan()
	row := &paletteRow{kind: paletteRoomRow, room: state.Room{ID: "!room:example.org"}}
	if block := plan.commitTarget(row); block == nil || block.roomID != row.room.ID {
		t.Fatalf("room in space: %+v", block)
	}
	row.room.IsSpace = true
	if plan.commitTarget(row) != nil || plan.commitTarget(nil) != nil || plan.commitTarget(&paletteRow{kind: paletteMoreRow}) != nil {
		t.Fatal("cannot commit a second space, missing highlight or pagination row")
	}
}

func TestDirectoryMergePriorityAndPagination(t *testing.T) {
	bridge := matrix.DirectoryRoom{RoomID: "!bridge:example.org", Alias: "#irc:example.org"}
	home := []matrix.DirectoryRoom{
		{RoomID: bridge.RoomID, Name: "Listed", Members: 99, Joined: true},
		{RoomID: "!a:example.org", Members: 2, Joined: true},
		{RoomID: "!b:example.org", Members: 5},
	}
	remote := []matrix.DirectoryRoom{
		{RoomID: bridge.RoomID, Via: "remote.example"},
		{RoomID: home[1].RoomID, Name: "Alpha", Members: 8, Via: "remote.example"},
		{RoomID: "!c:example.org", Members: 5},
	}
	got := matrix.MergeDirectoryRooms([]matrix.DirectoryRoom{bridge, bridge}, home, remote)
	bridge.Joined, bridge.Via = true, "remote.example"
	alpha := remote[1]
	alpha.Joined = true
	want := []matrix.DirectoryRoom{bridge, alpha, home[2], remote[2]}
	if !slices.Equal(got, want) {
		t.Fatalf("merged rooms: %+v, want %+v", got, want)
	}
	next := matrix.MergeDirectoryRooms(got, []matrix.DirectoryRoom{{RoomID: alpha.RoomID, Members: 20, Via: "other.example"}})
	if !slices.Equal(next, want) {
		t.Fatalf("later page replaced an earlier listing: %+v", next)
	}
}
