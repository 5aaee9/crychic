// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"crychic/internal/matrix"
)

func TestMergeDirectoryRooms(t *testing.T) {
	bridged := []matrix.DirectoryRoom{{RoomID: "!m", Alias: "#irc_#m"}}
	listed := []matrix.DirectoryRoom{{RoomID: "!a", Name: "Alpha"}, {RoomID: "!m", Name: "Matrix"}}
	got := mergeDirectoryRooms(bridged, listed)
	want := []matrix.DirectoryRoom{{RoomID: "!m", Alias: "#irc_#m"}, {RoomID: "!a", Name: "Alpha"}}
	if !slices.Equal(got, want) {
		t.Fatalf("rooms = %+v", got)
	}
	if got := mergeDirectoryRooms(nil, listed); !slices.Equal(got, listed) {
		t.Fatalf("without bridged rooms the list stays: %+v", got)
	}
	// Duplicates from later pages keep Joined and fill an empty Via.
	first := []matrix.DirectoryRoom{{RoomID: "!m", Via: "own.example"}}
	second := []matrix.DirectoryRoom{{RoomID: "!m", Joined: true, Via: "remote.example"}}
	got = mergeDirectoryRooms(first, second)
	if len(got) != 1 || !got[0].Joined || got[0].Via != "own.example" {
		t.Fatalf("merged duplicate = %+v, want Joined with original Via", got)
	}
}

func TestMergeDirectoryUsers(t *testing.T) {
	listed := []matrix.DirectoryUser{{UserID: "@alice:x", DisplayName: "Alice"}}
	bridged := []matrix.DirectoryUser{{UserID: "@alice:x", DisplayName: "alice"}, {UserID: "@irc_bob:x", DisplayName: "bob"}}
	got := mergeDirectoryUsers(listed, bridged)
	want := []matrix.DirectoryUser{{UserID: "@alice:x", DisplayName: "Alice"}, {UserID: "@irc_bob:x", DisplayName: "bob"}}
	if !slices.Equal(got, want) {
		t.Fatalf("users = %+v", got)
	}
}
