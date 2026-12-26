// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestConvertRoomKeepsReplacement(t *testing.T) {
	t.Parallel()
	const (
		oldRoom = id.RoomID("!old:example.org")
		newRoom = id.RoomID("!new:example.org")
	)
	var s *Service
	if r := s.convertRoom(&database.Room{ID: oldRoom}, nil); r.ReplacedBy != "" {
		t.Fatalf("ReplacedBy = %q without a tombstone, want empty", r.ReplacedBy)
	}
	r := s.convertRoom(&database.Room{ID: oldRoom, Tombstone: &event.TombstoneEventContent{ReplacementRoom: newRoom}}, nil)
	if r.ReplacedBy != newRoom {
		t.Fatalf("ReplacedBy = %q, want %q", r.ReplacedBy, newRoom)
	}
}
