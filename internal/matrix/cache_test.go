// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"

	"crychic/internal/state"
)

func TestEventLRU(t *testing.T) {
	t.Parallel()
	c := newEventLRU(2)
	e1 := &database.Event{RowID: 1, ID: "$e1"}
	e2 := &database.Event{RowID: 2, ID: "$e2"}
	e3 := &database.Event{RowID: 3, ID: "$e3"}

	c.Put(1, e1)
	c.Put(2, e2)
	_ = c.Get(1) // promote 1
	c.Put(3, e3) // should evict 2

	if c.Get(2) != nil || c.GetByID("$e2") != nil {
		t.Fatal("expected row 2 to be evicted from both RowID and EventID indexes")
	}
	if c.Get(1) != e1 || c.GetByID("$e1") != e1 || c.Get(3) != e3 || c.GetByID("$e3") != e3 {
		t.Fatal("expected rows 1 and 3 to remain in both indexes")
	}
}

func TestReplyFallbackAndSnippet(t *testing.T) {
	t.Parallel()
	raw := "> <@alice:example.org> First line\n> Second line\n\nMy actual reply"
	sender, snippet := parseReplyFallback(raw)
	if sender != "@alice:example.org" {
		t.Fatalf("sender = %q, want @alice:example.org", sender)
	}
	if snippet != "First line Second line" {
		t.Fatalf("snippet = %q, want %q", snippet, "First line Second line")
	}
}

func TestRoomLRUPinnedProtection(t *testing.T) {
	t.Parallel()
	r := newRoomLRU(2)
	r1 := id.RoomID("!r1:example.org")
	r2 := id.RoomID("!r2:example.org")
	r3 := id.RoomID("!r3:example.org")

	if ev := r.Touch(r1, r1); len(ev) != 0 {
		t.Fatalf("unexpected eviction: %v", ev)
	}
	if ev := r.Touch(r2, r1); len(ev) != 0 {
		t.Fatalf("unexpected eviction: %v", ev)
	}
	// Touch r3 while r1 (oldest) is pinned: r2 must be evicted instead of r1.
	ev := r.Touch(r3, r1)
	if len(ev) != 1 || ev[0] != r2 {
		t.Fatalf("evicted = %v, want [%s]", ev, r2)
	}
}

func TestEvictInactiveRoomsRespectsExplicitActiveRoom(t *testing.T) {
	t.Parallel()
	st := state.NewStore()
	active := id.RoomID("!active:example.org")
	inactive := id.RoomID("!inactive:example.org")
	st.WithLock(func(s *state.Store) {
		s.Members[active] = []state.Member{{UserID: "@a:example.org"}}
		s.Members[inactive] = []state.Member{{UserID: "@b:example.org"}}
	})
	svc := &Service{
		store:     st,
		roomState: testRoomState(nil),
	}
	svc.SetActiveRoom(active)
	svc.timeline.open(active, active)
	svc.timeline.open(inactive, active)
	svc.evictInactiveRooms([]id.RoomID{active, inactive})

	st.WithRLock(func(s *state.Store) {
		if len(s.Members[active]) != 1 {
			t.Fatalf("active room members evicted despite SetActiveRoom")
		}
		if len(s.Members[inactive]) != 0 {
			t.Fatalf("inactive room members not evicted")
		}
	})
	if _, already := svc.timeline.open(inactive, active); already {
		t.Fatal("an evicted room does not load again")
	}
}

func cacheTestEvent(s *Service, rowID database.EventRowID, ev *database.Event) {
	s.timeline.lock()
	defer s.timeline.mu.Unlock()
	s.timeline.events.Put(rowID, ev)
}
