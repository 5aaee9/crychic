// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestRoomFavouriteAndLowPriorityExclude(t *testing.T) {
	r := &Room{Tags: event.Tags{event.RoomTagLowPriority: {}, "u.work": {}}}
	shared := *r
	r.SetTag(event.RoomTagFavourite, event.TagMetadata{}, true)
	if !r.IsFavourite() || r.IsLowPriority() || !r.HasTag("u.work") {
		t.Fatalf("add favourite: %v", r.Tags)
	}
	if !shared.IsLowPriority() || shared.IsFavourite() {
		t.Fatalf("SetTag wrote into a shared map: %v", shared.Tags)
	}
	r.SetTag(event.RoomTagLowPriority, event.TagMetadata{}, true)
	if r.IsFavourite() || !r.IsLowPriority() {
		t.Fatalf("add low priority: %v", r.Tags)
	}
	r.SetTag(event.RoomTagFavourite, event.TagMetadata{}, false)
	if !r.IsLowPriority() {
		t.Fatal("removing favourite must not clear low priority")
	}
}

func TestRoomMarkedUnread(t *testing.T) {
	r := &Room{UnreadMessages: 2, UnreadNotifs: 1, UnreadHighlights: 1}
	if !r.IsUnread() {
		t.Fatal("room with unread counts should be unread")
	}
	r.SetMarkedUnread(false)
	if r.IsUnread() || r.UnreadHighlights != 0 {
		t.Fatalf("SetMarkedUnread(false) left %+v", r)
	}
	r.SetMarkedUnread(true)
	if !r.IsUnread() {
		t.Fatal("SetMarkedUnread(true) should make the room unread")
	}
}
