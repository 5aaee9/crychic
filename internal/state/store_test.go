// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestRoomsAndTimelineOrdering(t *testing.T) {
	st := state.NewStore()
	now := time.Now()

	favID := id.RoomID("!fav:matrix.org")
	rid := id.RoomID("!test:matrix.org")

	st.WithLock(func(s *state.Store) {
		s.Rooms[favID] = &state.Room{ID: favID, Name: "Saved", Tags: event.Tags{event.RoomTagFavourite: {}}, SortingTimestamp: now}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", SortingTimestamp: now}
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$2", Timestamp: now.Add(2 * time.Second), Body: "second"})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$1", Timestamp: now, Body: "first"})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$2", Timestamp: now.Add(2 * time.Second), Body: "second-edited"})
	})

	favs, rooms := st.RoomsForSpace(state.SpaceIDHome)
	if len(favs) != 1 || len(rooms) != 1 {
		t.Fatalf("expected 1 favourite and 1 room, got favs=%d rooms=%d", len(favs), len(rooms))
	}

	st.WithRLock(func(s *state.Store) {
		tl := s.Timelines[rid]
		if len(tl) != 2 {
			t.Fatalf("len(timeline) = %d, want 2", len(tl))
		}
		if tl[0].EventID != "$1" || tl[1].Body != "second-edited" {
			t.Fatalf("unexpected timeline order/content: %+v, %+v", tl[0], tl[1])
		}
	})
}

func TestMainTimelineSkipsThreadEvents(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$root", RoomID: rid})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$reply", RoomID: rid, ThreadRoot: "$root"})
		if tl := s.Timelines[rid]; len(tl) != 1 || tl[0].EventID != "$root" {
			t.Fatalf("main timeline = %v, want only the root", tl)
		}
	})
}

func TestThreadTimelineRouting(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$root", RoomID: rid, Body: "root", Timestamp: time.Unix(1, 0)})
		tt := s.OpenThreadLocked(rid, "$root")
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$b", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(3, 0)})
		s.UpsertThreadMessageLocked(rid, &state.Message{EventID: "$a", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(2, 0)})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$other", RoomID: rid, ThreadRoot: "$elsewhere", Timestamp: time.Unix(4, 0)})

		var got []id.EventID
		for _, m := range tt.Messages {
			got = append(got, m.EventID)
		}
		if !slices.Equal(got, []id.EventID{"$root", "$a", "$b"}) {
			t.Fatalf("thread = %v, want root then replies in time order", got)
		}
		if len(s.Timelines[rid]) != 1 {
			t.Fatalf("main timeline = %v, want only the root", s.Timelines[rid])
		}

		// An edit of the root reaches both timelines.
		mainRev, threadRev := s.TimelineRev[rid], tt.Rev
		s.ForEachRoomTimelineLocked(rid, func(msgs []*state.Message) bool {
			for _, m := range msgs {
				if m.EventID == "$root" && m.Body != "edited" {
					m.Body = "edited"
					return true
				}
			}
			return false
		})
		if s.TimelineRev[rid] == mainRev || tt.Rev == threadRev || tt.Messages[0].Body != "edited" {
			t.Fatal("editing the root did not update both timelines")
		}
	})
}

func TestReadPositionTracking(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!room:example.org")
	base := time.Now().Truncate(time.Second)

	m1 := &state.Message{EventID: "$1", Timestamp: base, Body: "one"}
	m2 := &state.Message{EventID: "$2", Timestamp: base.Add(1 * time.Second), Body: "two"}
	m3 := &state.Message{EventID: "$3", Timestamp: base.Add(2 * time.Second), Body: "three"}
	m4 := &state.Message{EventID: "$4", Timestamp: base.Add(3 * time.Second), Body: "four"}

	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
		s.UpsertMessageLocked(rid, m1)
		s.UpsertMessageLocked(rid, m2)
		s.UpsertMessageLocked(rid, m3)
		s.UpsertMessageLocked(rid, m4)

		if !s.AdvanceReadPositionLocked(rid, m2) {
			t.Fatal("expected initial AdvanceReadPositionLocked to succeed")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 2 || idx != 1 {
			t.Fatalf("UnreadCountAfterReadLocked = (%d, %d), want (2, 1)", cnt, idx)
		}
		if cnt, evID := s.UnreadSummaryLocked(rid); cnt != 2 || evID != "$2" {
			t.Fatalf("UnreadSummaryLocked = (%d, %q), want (2, $2)", cnt, evID)
		}

		// Scrolling up to an older message must NOT move the read marker backward.
		if s.AdvanceReadPositionLocked(rid, m1) {
			t.Fatal("expected AdvanceReadPositionLocked not to move backward")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 2 || idx != 1 {
			t.Fatalf("after backward attempt: got (%d, %d), want (2, 1)", cnt, idx)
		}

		// Advancing to latest clears unread count.
		if !s.AdvanceReadPositionLocked(rid, m4) {
			t.Fatal("expected AdvanceReadPositionLocked to advance to m4")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 0 || idx != 3 {
			t.Fatalf("at latest: got (%d, %d), want (0, 3)", cnt, idx)
		}

		// Timestamp fallback when saved event is older than loaded timeline.
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$older", Timestamp: base.Add(500 * time.Millisecond)}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 3 || idx != 0 {
			t.Fatalf("timestamp fallback: got (%d, %d), want (3, 0)", cnt, idx)
		}
		if cnt, evID := s.UnreadSummaryLocked(rid); cnt != 3 || evID != "$1" {
			t.Fatalf("UnreadSummaryLocked timestamp fallback = (%d, %q), want (3, $1)", cnt, evID)
		}

		// Own messages and pending local echoes must never count as unread.
		s.Account.UserID = "@me:example.org"
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$4", Timestamp: m4.Timestamp}
		pendingOwn := &state.Message{
			EventID:   "~txn1",
			Sender:    "@me:example.org",
			Timestamp: base.Add(4 * time.Second),
			Body:      "my reply",
			IsPending: true,
		}
		s.UpsertMessageLocked(rid, pendingOwn)
		if s.AdvanceReadPositionLocked(rid, pendingOwn) {
			t.Fatal("expected pending message not to be stored as read position")
		}
		if cnt, _ := s.UnreadCountAfterReadLocked(rid); cnt != 0 {
			t.Fatalf("pending own reply counted as unread: got %d, want 0", cnt)
		}
		confirmedOwn := &state.Message{
			EventID:   "$5",
			Sender:    "@me:example.org",
			Timestamp: base.Add(5 * time.Second),
			Body:      "my reply",
		}
		s.UpsertMessageLocked(rid, confirmedOwn)
		if cnt, _ := s.UnreadCountAfterReadLocked(rid); cnt != 0 {
			t.Fatalf("confirmed own reply counted as unread: got %d, want 0", cnt)
		}
	})
}

func TestApplyReceiptsSingleLatestPerUser(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!dm:example.org")
	t0 := time.Date(2026, 12, 6, 17, 28, 0, 0, time.UTC)

	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		for i := 0; i < 4; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:     id.EventID("$m" + string(rune('0'+i))),
				RoomID:      rid,
				TimelinePos: state.TimelinePos{Rank: 0, Seq: int64(i + 1)},
				Sender:      "@alice:example.org",
				Timestamp:   t0.Add(time.Duration(i) * time.Minute),
			})
		}

		// Sync 1: alice reads $m1
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m1", Timestamp: t0.Add(time.Minute)},
		})
		// Sync 2: alice reads $m2, then $m3 (and our own receipt arrives on $m3)
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
		})
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
			{UserID: "@me:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
		})

		// Pagination brings an older receipt for alice on $m0: must NOT pull alice backward.
		revBefore := s.ReceiptsRev[rid]
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m0", TimelinePos: state.TimelinePos{Rank: 0, Seq: 1}, Timestamp: t0},
		})
		if s.ReceiptsRev[rid] != revBefore {
			t.Fatalf("older receipt bumped ReceiptsRev from %d to %d", revBefore, s.ReceiptsRev[rid])
		}

		// An unknown/unpersisted event (zero TimelinePos) with a newer timestamp must NOT
		// overwrite alice's resolved receipt.
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$unknown", Timestamp: t0.Add(10 * time.Minute)},
		})
		if got := s.ReadReceipts[rid]["@alice:example.org"]; got.EventID != "$m3" || got.TimelinePos.Seq != 4 {
			t.Fatalf("unknown receipt overwrote alice: got %+v, want $m3 seq=4", got)
		}

		// A hidden event with a resolved TimelinePos after $m3 advances alice monotonically.
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$react", TimelinePos: state.TimelinePos{Rank: 0, Seq: 5}, Timestamp: t0.Add(4 * time.Minute)},
		})

		// Multi-member room: bob and carol read $m2, then bob advances to $m3.
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@bob:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
			{UserID: "@carol:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
		})
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@bob:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
		})

		roomMap := s.ReadReceipts[rid]
		if got := roomMap["@alice:example.org"]; got.EventID != "$react" || got.TimelinePos.Seq != 5 {
			t.Fatalf("alice receipt = %+v, want $react seq=5", got)
		}
		if got := roomMap["@bob:example.org"]; got.EventID != "$m3" || got.TimelinePos.Seq != 4 {
			t.Fatalf("bob receipt = %+v, want $m3 seq=4", got)
		}
		if got := roomMap["@carol:example.org"]; got.EventID != "$m2" || got.TimelinePos.Seq != 3 {
			t.Fatalf("carol receipt = %+v, want $m2 seq=3", got)
		}
		if _, hasSelf := roomMap["@me:example.org"]; hasSelf {
			t.Fatalf("own user receipt should not be stored in ReadReceipts")
		}
	})
}

func TestInvitesForSpace(t *testing.T) {
	st := state.NewStore()
	now := time.Now()
	st.WithLock(func(s *state.Store) {
		s.Invites["!old:example.org"] = state.Invite{RoomID: "!old:example.org", ReceivedAt: now.Add(-time.Hour)}
		s.Invites["!new:example.org"] = state.Invite{RoomID: "!new:example.org", ReceivedAt: now}
		s.Invites["!dm:example.org"] = state.Invite{RoomID: "!dm:example.org", IsDirect: true, ReceivedAt: now}
		s.Invites["!space:example.org"] = state.Invite{RoomID: "!space:example.org", IsSpace: true, ReceivedAt: now}
	})
	ids := func(space id.RoomID) []id.RoomID {
		var out []id.RoomID
		for _, inv := range st.InvitesForSpace(space, state.RoomKindAll) {
			out = append(out, inv.RoomID)
		}
		return out
	}

	if got, want := ids(state.SpaceIDHome), []id.RoomID{"!dm:example.org", "!new:example.org", "!old:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("Home invites = %v, want %v", got, want)
	}
	if got, want := ids(state.SpaceIDDMs), []id.RoomID{"!dm:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("DM invites = %v, want %v", got, want)
	}
	if got := ids("!space:example.org"); len(got) != 0 {
		t.Fatalf("Matrix space invites = %v, want none", got)
	}
}

func TestRebuildSpacesUnreadFromInvites(t *testing.T) {
	st := state.NewStore()
	spaceUnread := func(sid id.RoomID) bool {
		var unread bool
		st.WithRLock(func(s *state.Store) {
			for _, sp := range s.Spaces {
				if sp.ID == sid {
					unread = sp.HasUnread
				}
			}
		})
		return unread
	}

	st.WithLock(func(s *state.Store) {
		s.Invites["!grp:example.org"] = state.Invite{RoomID: "!grp:example.org"}
		s.Invites["!dm:example.org"] = state.Invite{RoomID: "!dm:example.org", IsDirect: true}
		s.Invites["!sp:example.org"] = state.Invite{RoomID: "!sp:example.org", IsSpace: true}
		s.RebuildSpacesLocked()
	})
	if !spaceUnread(state.SpaceIDHome) || !spaceUnread(state.SpaceIDDMs) {
		t.Fatalf("expected Home and DMs unread with pending invites, got home=%v dm=%v",
			spaceUnread(state.SpaceIDHome), spaceUnread(state.SpaceIDDMs))
	}

	st.WithLock(func(s *state.Store) {
		delete(s.Invites, "!grp:example.org")
		delete(s.Invites, "!dm:example.org")
		s.RebuildSpacesLocked()
	})
	if spaceUnread(state.SpaceIDHome) || spaceUnread(state.SpaceIDDMs) {
		t.Fatalf("space invite alone should not mark Home or DMs unread, got home=%v dm=%v",
			spaceUnread(state.SpaceIDHome), spaceUnread(state.SpaceIDDMs))
	}
}

func TestSpaceRoomIDs(t *testing.T) {
	st := state.NewStore()
	for _, rid := range []id.RoomID{"!parent", "!sub", "!empty"} {
		st.Rooms[rid] = &state.Room{ID: rid, IsSpace: true}
	}
	for _, rid := range []id.RoomID{"!direct", "!deep", "!other"} {
		st.Rooms[rid] = &state.Room{ID: rid}
	}
	st.SpaceEdges["!parent"] = []id.RoomID{"!direct", "!sub", "!missing"}
	st.SpaceEdges["!sub"] = []id.RoomID{"!deep", "!parent"}
	if got, want := st.SpaceRoomIDs("!parent"), []id.RoomID{"!deep", "!direct"}; !slices.Equal(got, want) {
		t.Errorf("rooms = %v, want %v", got, want)
	}
	for _, sid := range []id.RoomID{"!empty", "!unknown", ""} {
		if got := st.SpaceRoomIDs(sid); len(got) != 0 {
			t.Errorf("rooms for %q = %v, want none", sid, got)
		}
	}
}

func TestNestedSpaces(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		sub    = id.RoomID("!sub:example.org")
		subsub = id.RoomID("!subsub:example.org")
		direct = id.RoomID("!direct:example.org")
		deep   = id.RoomID("!deep:example.org")
		deeper = id.RoomID("!deeper:example.org")
		loner  = id.RoomID("!loner:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent", IsSpace: true}
		s.Rooms[sub] = &state.Room{ID: sub, Name: "Sub", IsSpace: true}
		s.Rooms[subsub] = &state.Room{ID: subsub, Name: "SubSub", IsSpace: true}
		s.Rooms[direct] = &state.Room{ID: direct, Name: "Direct"}
		s.Rooms[deep] = &state.Room{ID: deep, Name: "Deep"}
		s.Rooms[deeper] = &state.Room{ID: deeper, Name: "Deeper", UnreadMessages: 1}
		s.Rooms[loner] = &state.Room{ID: loner, Name: "Loner"}
		s.SpaceEdges[parent] = []id.RoomID{sub, direct}
		s.SpaceEdges[sub] = []id.RoomID{subsub, deep}
		s.SpaceEdges[subsub] = []id.RoomID{deeper}
		s.RebuildSpacesLocked()
	})

	railSpaces := func() (ids []id.RoomID, unread map[id.RoomID]bool) {
		unread = make(map[id.RoomID]bool)
		st.WithRLock(func(s *state.Store) {
			for _, sp := range s.Spaces {
				if sp.Kind == state.SpaceMatrix {
					ids = append(ids, sp.ID)
					unread[sp.ID] = sp.HasUnread
				}
			}
		})
		return ids, unread
	}
	roomIDs := func(space id.RoomID) []id.RoomID {
		favs, rooms := st.RoomsForSpace(space)
		var out []id.RoomID
		for _, r := range append(favs, rooms...) {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}

	ids, unread := railSpaces()
	if !slices.Equal(ids, []id.RoomID{parent}) {
		t.Fatalf("rail spaces = %v, want only the top-level space", ids)
	}
	if !unread[parent] {
		t.Fatal("parent space should be unread when a room in a nested sub-space is unread")
	}
	if got, want := roomIDs(parent), []id.RoomID{deep, deeper, direct}; !slices.Equal(got, want) {
		t.Fatalf("parent rooms = %v, want %v", got, want)
	}
	if got, want := roomIDs(sub), []id.RoomID{deep, deeper}; !slices.Equal(got, want) {
		t.Fatalf("sub-space rooms = %v, want %v", got, want)
	}
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{deep, deeper, direct, loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms = %v, want %v", got, want)
	}
	st.SetHomeHidesSpaceRooms(true)
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms hiding space rooms = %v, want %v", got, want)
	}

	// A sub-space whose parent was left, while stale edges remain, is top level again
	// and its parent's former rooms return to Home.
	st.WithLock(func(s *state.Store) {
		delete(s.Rooms, parent)
		s.RebuildSpacesLocked()
	})
	if ids, _ := railSpaces(); !slices.Equal(ids, []id.RoomID{sub}) {
		t.Fatalf("rail spaces after leaving parent = %v, want [%s]", ids, sub)
	}
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{direct, loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms after leaving parent = %v, want %v", got, want)
	}
}

func TestSpaceCycleStaysReachable(t *testing.T) {
	const (
		a    = id.RoomID("!a:example.org")
		b    = id.RoomID("!b:example.org")
		room = id.RoomID("!room:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[a] = &state.Room{ID: a, Name: "A", IsSpace: true}
		s.Rooms[b] = &state.Room{ID: b, Name: "B", IsSpace: true}
		s.Rooms[room] = &state.Room{ID: room, Name: "Room"}
		s.SpaceEdges[a] = []id.RoomID{b}
		s.SpaceEdges[b] = []id.RoomID{a, room}
		s.RebuildSpacesLocked()
	})
	var ids []id.RoomID
	st.WithRLock(func(s *state.Store) {
		for _, sp := range s.Spaces {
			if sp.Kind == state.SpaceMatrix {
				ids = append(ids, sp.ID)
			}
		}
	})
	if !slices.Equal(ids, []id.RoomID{a}) {
		t.Fatalf("rail spaces = %v, want exactly one entry for the cycle", ids)
	}
	if _, rooms := st.RoomsForSpace(a); len(rooms) != 1 || rooms[0].ID != room {
		t.Fatalf("rooms in cyclic space = %v, want [%s]", rooms, room)
	}
}

func TestTopLevelSpaceOrder(t *testing.T) {
	const (
		ordB   = id.RoomID("!z-ordered-b:example.org")
		ordA1  = id.RoomID("!y-ordered-a:example.org")
		ordA2  = id.RoomID("!x-ordered-a:example.org")
		freeB  = id.RoomID("!b-free:example.org")
		freeA  = id.RoomID("!a-free:example.org")
		sub1   = id.RoomID("!sub1:example.org")
		sub2   = id.RoomID("!sub2:example.org")
		inSub1 = id.RoomID("!in-sub1:example.org")
		inSub2 = id.RoomID("!in-sub2:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[ordB] = &state.Room{ID: ordB, Name: "Alpha", IsSpace: true, SpaceOrder: "b", HasSpaceOrder: true}
		s.Rooms[ordA1] = &state.Room{ID: ordA1, Name: "Beta", IsSpace: true, SpaceOrder: "a", HasSpaceOrder: true}
		s.Rooms[ordA2] = &state.Room{ID: ordA2, Name: "Gamma", IsSpace: true, SpaceOrder: "a", HasSpaceOrder: true}
		// Unordered spaces follow by room ID, not by name.
		s.Rooms[freeB] = &state.Room{ID: freeB, Name: "Aardvark", IsSpace: true}
		s.Rooms[freeA] = &state.Room{ID: freeA, Name: "Zebra", IsSpace: true}
		// Sub-spaces keep their name order whatever orders they carry.
		s.Rooms[sub1] = &state.Room{ID: sub1, Name: "Sub B", IsSpace: true, SpaceOrder: "a", HasSpaceOrder: true}
		s.Rooms[sub2] = &state.Room{ID: sub2, Name: "Sub A", IsSpace: true, SpaceOrder: "b", HasSpaceOrder: true}
		s.Rooms[inSub1] = &state.Room{ID: inSub1, Name: "In 1"}
		s.Rooms[inSub2] = &state.Room{ID: inSub2, Name: "In 2"}
		s.SpaceEdges[ordB] = []id.RoomID{sub1, sub2}
		s.SpaceEdges[sub1] = []id.RoomID{inSub1}
		s.SpaceEdges[sub2] = []id.RoomID{inSub2}
		s.RebuildSpacesLocked()
	})
	rail := func() []id.RoomID {
		var ids []id.RoomID
		st.WithRLock(func(s *state.Store) {
			for _, sp := range s.Spaces {
				if sp.Kind == state.SpaceMatrix {
					ids = append(ids, sp.ID)
				}
			}
		})
		return ids
	}
	if got, want := rail(), []id.RoomID{ordA2, ordA1, ordB, freeA, freeB}; !slices.Equal(got, want) {
		t.Fatalf("rail = %v, want %v", got, want)
	}
	st.WithRLock(func(s *state.Store) {
		if s.Spaces[0].Kind != state.SpaceHome || s.Spaces[1].Kind != state.SpaceDMs {
			t.Fatalf("Home and DMs should stay first, got %v", s.Spaces[:2])
		}
	})

	g := st.RoomGroupsForSpace(ordB, state.RoomFilter{}, state.RoomOrderActivity)
	if len(g.SubSpaces) != 2 || g.SubSpaces[0].Space.ID != sub2 || g.SubSpaces[1].Space.ID != sub1 {
		t.Fatalf("sub-spaces = %+v, want Sub A then Sub B", g.SubSpaces)
	}

	// Clearing an order sends the space back among the unordered ones.
	st.WithLock(func(s *state.Store) {
		s.Rooms[ordA2].SpaceOrder, s.Rooms[ordA2].HasSpaceOrder = "", false
		s.RebuildSpacesLocked()
	})
	if got, want := rail(), []id.RoomID{ordA1, ordB, freeA, freeB, ordA2}; !slices.Equal(got, want) {
		t.Fatalf("rail after clearing = %v, want %v", got, want)
	}
}

func TestSpaceCycleRootIgnoresOrder(t *testing.T) {
	const (
		a = id.RoomID("!a:example.org")
		b = id.RoomID("!b:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[a] = &state.Room{ID: a, Name: "A", IsSpace: true, SpaceOrder: "z", HasSpaceOrder: true}
		s.Rooms[b] = &state.Room{ID: b, Name: "B", IsSpace: true, SpaceOrder: "a", HasSpaceOrder: true}
		s.SpaceEdges[a] = []id.RoomID{b}
		s.SpaceEdges[b] = []id.RoomID{a}
		s.RebuildSpacesLocked()
	})
	st.WithRLock(func(s *state.Store) {
		if len(s.Spaces) != 3 || s.Spaces[2].ID != a {
			t.Fatalf("spaces = %v, want the cycle shown once through A", s.Spaces)
		}
	})
}

func TestRoomGroupsForSpace(t *testing.T) {
	const (
		parent  = id.RoomID("!parent:example.org")
		alpha   = id.RoomID("!alpha:example.org")
		beta    = id.RoomID("!beta:example.org")
		nested  = id.RoomID("!nested:example.org")
		lobby   = id.RoomID("!lobby:example.org")
		shared  = id.RoomID("!shared:example.org")
		deep    = id.RoomID("!deep:example.org")
		saved   = id.RoomID("!saved:example.org")
		quiet   = id.RoomID("!quiet:example.org")
		emptySp = id.RoomID("!empty:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		for _, sp := range []struct {
			id   id.RoomID
			name string
		}{{parent, "Parent"}, {alpha, "Alpha"}, {beta, "Beta"}, {nested, "Nested"}, {emptySp, "Empty"}} {
			s.Rooms[sp.id] = &state.Room{ID: sp.id, Name: sp.name, IsSpace: true}
		}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.Rooms[shared] = &state.Room{ID: shared, Name: "Shared"}
		s.Rooms[deep] = &state.Room{ID: deep, Name: "Deep"}
		s.Rooms[saved] = &state.Room{ID: saved, Name: "Saved", Tags: event.Tags{event.RoomTagFavourite: {}}}
		s.Rooms[quiet] = &state.Room{ID: quiet, Name: "Quiet", Tags: event.Tags{event.RoomTagLowPriority: {}}}
		// Beta lists Parent back, so the cycle must not pull Lobby into Beta.
		s.SpaceEdges[parent] = []id.RoomID{beta, alpha, emptySp, lobby}
		s.SpaceEdges[alpha] = []id.RoomID{shared, nested, saved, quiet}
		s.SpaceEdges[nested] = []id.RoomID{deep}
		s.SpaceEdges[beta] = []id.RoomID{shared, parent}
	})

	ids := func(rooms []*state.Room) []id.RoomID {
		var out []id.RoomID
		for _, r := range rooms {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	g := st.RoomGroupsForSpace(parent, state.RoomFilter{}, state.RoomOrderActivity)
	if got := ids(g.Favourites); !slices.Equal(got, []id.RoomID{saved}) {
		t.Fatalf("favourites = %v", got)
	}
	if got := ids(g.LowPriority); !slices.Equal(got, []id.RoomID{quiet}) {
		t.Fatalf("low priority = %v", got)
	}
	if got := ids(g.Rooms); !slices.Equal(got, []id.RoomID{lobby}) {
		t.Fatalf("direct rooms = %v, want [%s]", got, lobby)
	}
	if len(g.SubSpaces) != 3 || g.SubSpaces[0].Space.ID != alpha || g.SubSpaces[1].Space.ID != beta || g.SubSpaces[2].Space.ID != emptySp {
		t.Fatalf("sub-space groups = %+v, want Alpha, Beta, then the empty space", g.SubSpaces)
	}
	if g := st.RoomGroupsForSpace(parent, state.RoomFilter{UnreadOnly: true}, state.RoomOrderActivity); len(g.SubSpaces) != 0 {
		t.Fatalf("unread-only sub-space groups = %+v, want none", g.SubSpaces)
	}
	if got := ids(g.SubSpaces[0].Rooms); !slices.Equal(got, []id.RoomID{deep, shared}) {
		t.Fatalf("Alpha rooms = %v, want nested rooms flattened in", got)
	}
	if got := ids(g.SubSpaces[1].Rooms); !slices.Equal(got, []id.RoomID{shared}) {
		t.Fatalf("Beta rooms = %v, want [%s]", got, shared)
	}

	if g := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity); len(g.SubSpaces) != 0 {
		t.Fatalf("Home should have no sub-space groups, got %+v", g.SubSpaces)
	}

	if got := st.DirectParentsWithin(parent, shared); !slices.Equal(got, []id.RoomID{beta, alpha}) {
		t.Fatalf("parents of Shared = %v, want Beta then Alpha", got)
	}
	if got := st.DirectParentsWithin(parent, deep); !slices.Equal(got, []id.RoomID{nested}) {
		t.Fatalf("parents of Deep = %v, want [%s]", got, nested)
	}
	if got := st.DirectParentsWithin(alpha, lobby); len(got) != 0 {
		t.Fatalf("parents of Lobby within Alpha = %v, want none", got)
	}
}

func TestServerNoticeRoomGrouping(t *testing.T) {
	const (
		notices = id.RoomID("!notices:example.org")
		dm      = id.RoomID("!dm:example.org")
		lobby   = id.RoomID("!lobby:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		// Servers invite the user to the notices room, so it may be marked direct.
		s.Rooms[notices] = &state.Room{ID: notices, Name: "Server Notices", DMUserID: "@notices:example.org", Tags: event.Tags{event.RoomTagServerNotice: {}, event.RoomTagFavourite: {}}, UnreadMessages: 1}
		s.Rooms[dm] = &state.Room{ID: dm, Name: "Bob", DMUserID: "@bob:example.org"}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.RebuildSpacesLocked()
	})

	home := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	if len(home.ServerNotices) != 1 || home.ServerNotices[0].ID != notices {
		t.Fatalf("server notices = %+v", home.ServerNotices)
	}
	if len(home.Favourites) != 0 || len(home.Rooms) != 2 || !slices.ContainsFunc(home.Rooms, func(r *state.Room) bool { return r.ID == dm }) {
		t.Fatalf("favourites = %+v, rooms = %+v", home.Favourites, home.Rooms)
	}
	dms := st.RoomGroupsForSpace(state.SpaceIDDMs, state.RoomFilter{}, state.RoomOrderActivity)
	if len(dms.ServerNotices) != 0 || len(dms.Rooms) != 1 || dms.Rooms[0].ID != dm {
		t.Fatalf("DMs = %+v", dms)
	}
	st.WithRLock(func(s *state.Store) {
		for _, sp := range s.Spaces {
			if sp.ID == state.SpaceIDHome && !sp.HasUnread {
				t.Fatal("unread server notice did not mark Home unread")
			}
			if sp.ID == state.SpaceIDDMs && sp.HasUnread {
				t.Fatal("unread server notice marked DMs unread")
			}
		}
	})
}

func TestAdoptReadMarker(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	tests := []struct {
		name    string
		local   state.ReadPosition
		marker  id.EventID
		ts      time.Time
		want    state.ReadPosition
		changed bool
	}{
		{"no local position", state.ReadPosition{}, "$m2", at(2), state.ReadPosition{EventID: "$m2", Timestamp: at(2)}, true},
		{"newer in window drops anchor", state.ReadPosition{EventID: "$m1", Timestamp: at(1), ScrollAnchorID: "$m0"}, "$m3", at(3), state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, true},
		{"older in window", state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, "$m1", at(1), state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, false},
		{"newer outside window", state.ReadPosition{EventID: "$m4", Timestamp: at(4)}, "$far", at(60), state.ReadPosition{EventID: "$far", Timestamp: at(60)}, true},
		{"older outside window", state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, "$old", at(-60), state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, false},
		{"unknown time outside window", state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, "$far", time.Time{}, state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				for i := range 5 {
					s.Timelines[rid] = append(s.Timelines[rid], &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid, Timestamp: at(i)})
				}
				if tt.local != (state.ReadPosition{}) {
					s.ReadPositions[rid] = tt.local
				}
				if changed := s.AdoptReadMarkerLocked(rid, tt.marker, tt.ts); changed != tt.changed {
					t.Fatalf("changed = %v, want %v", changed, tt.changed)
				}
				if got := s.ReadPositions[rid]; got != tt.want {
					t.Fatalf("position = %+v, want %+v", got, tt.want)
				}
			})
		})
	}
}

func TestUnreadCountUsesServerCountForUntimedPositionOutsideWindow(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, UnreadMessages: 30, UnreadMainMessages: 30}
		for i := range 10 {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid, Timestamp: time.Now()})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$synced-marker"}
		if count, idx := s.UnreadCountAfterReadLocked(rid); count != 30 || idx != -1 {
			t.Fatalf("UnreadCountAfterReadLocked = (%d, %d), want (30, -1)", count, idx)
		}
	})
}

func TestRoomGroupsOrder(t *testing.T) {
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!b:example.org"] = &state.Room{ID: "!b:example.org", Name: "beta", SortingTimestamp: now}
		s.Rooms["!a:example.org"] = &state.Room{ID: "!a:example.org", Name: "Alpha", SortingTimestamp: now.Add(-time.Hour), UnreadMessages: 1}
		s.Rooms["!c:example.org"] = &state.Room{ID: "!c:example.org", Name: "Gamma", SortingTimestamp: now.Add(-2 * time.Hour)}
		s.Rooms["!d:example.org"] = &state.Room{ID: "!d:example.org", Name: "delta", SortingTimestamp: now.Add(-3 * time.Hour), MarkedUnread: true}
	})
	for _, tc := range []struct {
		order state.RoomOrder
		want  []id.RoomID
	}{
		{state.RoomOrderActivity, []id.RoomID{"!b:example.org", "!a:example.org", "!c:example.org", "!d:example.org"}},
		{state.RoomOrderUnreadFirst, []id.RoomID{"!a:example.org", "!d:example.org", "!b:example.org", "!c:example.org"}},
		{state.RoomOrderName, []id.RoomID{"!a:example.org", "!b:example.org", "!d:example.org", "!c:example.org"}},
	} {
		var got []id.RoomID
		for _, r := range st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, tc.order).Rooms {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("order %d = %v, want %v", tc.order, got, tc.want)
		}
	}
}

func TestRoomGroupsFilter(t *testing.T) {
	const space = id.RoomID("!space:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms["!quiet:example.org"] = &state.Room{ID: "!quiet:example.org", Name: "Quiet"}
		s.Rooms["!unread:example.org"] = &state.Room{ID: "!unread:example.org", Name: "Unread", UnreadMessages: 2}
		s.Rooms["!ping:example.org"] = &state.Room{ID: "!ping:example.org", Name: "Ping", UnreadMessages: 1, UnreadHighlights: 1}
		s.Rooms["!muted:example.org"] = &state.Room{ID: "!muted:example.org", Name: "Muted", NotifyLevel: state.RoomNotifyMute}
		s.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", Name: "Bob", DMUserID: "@bob:example.org"}
		s.SpaceEdges[space] = []id.RoomID{"!quiet:example.org", "!dm:example.org"}
		s.RebuildSpacesLocked()
	})
	ids := func(space id.RoomID, f state.RoomFilter) []id.RoomID {
		var out []id.RoomID
		for _, r := range st.RoomGroupsForSpace(space, f, state.RoomOrderName).Rooms {
			out = append(out, r.ID)
		}
		return out
	}
	for _, tc := range []struct {
		name   string
		space  id.RoomID
		filter state.RoomFilter
		want   []id.RoomID
	}{
		{"unread", state.SpaceIDHome, state.RoomFilter{UnreadOnly: true}, []id.RoomID{"!ping:example.org", "!unread:example.org"}},
		{"mentions", state.SpaceIDHome, state.RoomFilter{MentionsOnly: true}, []id.RoomID{"!ping:example.org"}},
		{"hide muted", state.SpaceIDHome, state.RoomFilter{HideMuted: true}, []id.RoomID{"!dm:example.org", "!ping:example.org", "!quiet:example.org", "!unread:example.org"}},
		{"direct", state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindDirect}, []id.RoomID{"!dm:example.org"}},
		{"group", state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindGroup}, []id.RoomID{"!muted:example.org", "!ping:example.org", "!quiet:example.org", "!unread:example.org"}},
		{"kind ignored in spaces", space, state.RoomFilter{Kind: state.RoomKindGroup}, []id.RoomID{"!dm:example.org", "!quiet:example.org"}},
	} {
		if got := ids(tc.space, tc.filter); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDirectMessageRequiresMDirectAndAtMostTwoMembers(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!dm2:example.org"] = &state.Room{ID: "!dm2:example.org", Name: "Alice", DMUserID: "@alice:example.org", MemberCount: 2}
		s.Rooms["!dm3:example.org"] = &state.Room{ID: "!dm3:example.org", Name: "Alice & Carol", DMUserID: "@alice:example.org", MemberCount: 3}
		s.Rooms["!grp2:example.org"] = &state.Room{ID: "!grp2:example.org", Name: "Two-person Group", MemberCount: 2}
		s.RebuildSpacesLocked()
	})
	ids := func(space id.RoomID, f state.RoomFilter) []id.RoomID {
		var out []id.RoomID
		for _, r := range st.RoomGroupsForSpace(space, f, state.RoomOrderName).Rooms {
			out = append(out, r.ID)
		}
		return out
	}
	if got, want := ids(state.SpaceIDDMs, state.RoomFilter{}), []id.RoomID{"!dm2:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("DMs space = %v, want %v", got, want)
	}
	if got, want := ids(state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindDirect}), []id.RoomID{"!dm2:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("direct filter = %v, want %v", got, want)
	}
	if got, want := ids(state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindGroup}), []id.RoomID{"!dm3:example.org", "!grp2:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("group filter = %v, want %v", got, want)
	}
}

// The local echo a send returns can land after the sent event replaced it.
func TestUpsertKeepsSentMessageOverLateLocalEcho(t *testing.T) {
	st := state.NewStore()
	room := id.RoomID("!r:example.org")
	echo := func() *state.Message {
		return &state.Message{EventID: "~hicli-1", TransactionID: "hicli-1", RoomID: room, Body: "hi", IsPending: true}
	}
	st.UpsertMessageLocked(room, echo())
	st.UpsertMessageLocked(room, &state.Message{EventID: "$sent", TransactionID: "hicli-1", RoomID: room, Body: "hi"})
	st.UpsertMessageLocked(room, echo())
	tl := st.Timelines[room]
	if len(tl) != 1 || tl[0].IsPending || tl[0].EventID != "$sent" {
		t.Fatalf("timeline = %+v, want the sent message only", tl)
	}
	// A failed retry still shows.
	failed := echo()
	failed.SendError = "boom"
	st.UpsertMessageLocked(room, failed)
	if tl := st.Timelines[room]; len(tl) != 1 || tl[0].SendError != "boom" {
		t.Fatalf("timeline = %+v, want the failed echo", tl)
	}
}

func TestUnsupportedMessageState(t *testing.T) {
	m := &state.Message{
		EventID:         "$poll1",
		RoomID:          "!r:example.org",
		Sender:          "@alice:example.org",
		UnsupportedType: "m.poll.start",
	}
	if m.AcceptsEdits() {
		t.Fatal("unsupported placeholder must not accept edits")
	}
	ref := state.ReplyRefFromMessage(m)
	if ref.UnsupportedType != "m.poll.start" || !ref.Resolved {
		t.Fatalf("ReplyRefFromMessage = %+v, want UnsupportedType=m.poll.start", ref)
	}
	p := state.MessagePreview{Kind: state.PreviewUnsupported, Text: "m.poll.start"}
	if !p.HasContent() {
		t.Fatal("PreviewUnsupported must report HasContent() = true")
	}
	m.MarkRedacted("@alice:example.org", "Alice", "")
	if !m.IsRedacted || m.UnsupportedType != "" {
		t.Fatalf("MarkRedacted left UnsupportedType=%q", m.UnsupportedType)
	}
	redRef := state.ReplyRefFromMessage(m)
	if !redRef.IsRedacted || redRef.UnsupportedType != "" {
		t.Fatalf("redacted ReplyRefFromMessage = %+v, want empty UnsupportedType", redRef)
	}
}

func TestRoomGroupsInSpaceOrder(t *testing.T) {
	const (
		space   = id.RoomID("!space:example.org")
		subA    = id.RoomID("!suba:example.org")
		subB    = id.RoomID("!subb:example.org")
		first   = id.RoomID("!first:example.org")
		second  = id.RoomID("!second:example.org")
		loose   = id.RoomID("!loose:example.org")
		inSubA1 = id.RoomID("!insuba1:example.org")
		inSubA2 = id.RoomID("!insuba2:example.org")
	)
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms[subA] = &state.Room{ID: subA, Name: "Alpha", IsSpace: true}
		s.Rooms[subB] = &state.Room{ID: subB, Name: "Beta", IsSpace: true}
		// Activity order is loose, second, first; the space's order differs.
		s.Rooms[first] = &state.Room{ID: first, Name: "First", SortingTimestamp: now.Add(-2 * time.Minute)}
		s.Rooms[second] = &state.Room{ID: second, Name: "Second", SortingTimestamp: now.Add(-time.Minute)}
		s.Rooms[loose] = &state.Room{ID: loose, Name: "Loose", SortingTimestamp: now}
		s.Rooms[inSubA1] = &state.Room{ID: inSubA1, Name: "A1", SortingTimestamp: now}
		s.Rooms[inSubA2] = &state.Room{ID: inSubA2, Name: "A2", SortingTimestamp: now.Add(-time.Minute)}
		s.SpaceEdges[space] = []id.RoomID{loose, second, first, subA, subB}
		s.SpaceChildOrders[space] = map[id.RoomID]string{first: "a", second: "b", subB: "a", subA: "b"}
		s.SpaceEdges[subA] = []id.RoomID{inSubA1, inSubA2}
		s.SpaceChildOrders[subA] = map[id.RoomID]string{inSubA2: "a"}
	})
	ids := func(rooms []*state.Room) []id.RoomID {
		var out []id.RoomID
		for _, r := range rooms {
			out = append(out, r.ID)
		}
		return out
	}

	g := st.RoomGroupsForSpace(space, state.RoomFilter{}, state.RoomOrderSpace)
	if got := ids(g.Rooms); !slices.Equal(got, []id.RoomID{first, second, loose}) {
		t.Fatalf("rooms = %v, want ordered rooms first, then the unordered one", got)
	}
	if len(g.SubSpaces) != 2 || g.SubSpaces[0].Space.ID != subB || g.SubSpaces[1].Space.ID != subA {
		t.Fatalf("sub-spaces = %+v, want Beta then Alpha", g.SubSpaces)
	}
	if got := ids(g.SubSpaces[1].Rooms); !slices.Equal(got, []id.RoomID{inSubA2, inSubA1}) {
		t.Fatalf("Alpha rooms = %v, want A2 then A1", got)
	}
	if got := ids(st.RoomGroupsForSpace(space, state.RoomFilter{}, state.RoomOrderActivity).Rooms); !slices.Equal(got, []id.RoomID{loose, second, first}) {
		t.Fatalf("activity order = %v", got)
	}

	items, index := st.SpaceChildSiblings(space, second)
	var siblings []id.RoomID
	for _, it := range items {
		siblings = append(siblings, it.RoomID)
	}
	if index != 1 || !slices.Equal(siblings, []id.RoomID{first, second, loose}) {
		t.Fatalf("siblings of Second = %v at %d", siblings, index)
	}
	if items, index := st.SpaceChildSiblings(space, subA); index != 1 || len(items) != 2 {
		t.Fatalf("siblings of Alpha = %+v at %d, want the two sub-spaces", items, index)
	}
}

func TestRoomGroupsUserTags(t *testing.T) {
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!plain:x"] = &state.Room{ID: "!plain:x", Name: "Plain"}
		s.Rooms["!late:x"] = &state.Room{ID: "!late:x", Name: "Late", SortingTimestamp: now,
			Tags: event.Tags{"u.work": {}}}
		s.Rooms["!second:x"] = &state.Room{ID: "!second:x", Name: "Second",
			Tags: event.Tags{"u.work": {Order: "0.7"}}}
		s.Rooms["!first:x"] = &state.Room{ID: "!first:x", Name: "First",
			Tags: event.Tags{"u.work": {Order: "0.2"}, "u.art": {}, event.RoomTagFavourite: {}}}
	})
	g := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	var got []string
	for _, tg := range g.Tags {
		for _, r := range tg.Rooms {
			got = append(got, string(tg.Tag)+" "+r.Name)
		}
	}
	want := []string{"u.art First", "u.work First", "u.work Second", "u.work Late"}
	if !slices.Equal(got, want) {
		t.Fatalf("tag groups = %v, want %v", got, want)
	}
	if len(g.Favourites) != 1 || len(g.Rooms) != 1 || g.Rooms[0].Name != "Plain" {
		t.Fatalf("favourites = %v, rooms = %v", g.Favourites, g.Rooms)
	}
}

func TestNameBesideUserID(t *testing.T) {
	const uid = id.UserID("@alice:example.org")
	cases := map[string]string{
		"Alice (@alice:example.org)": "Alice",
		"Alice":                      "Alice",
		"Alice (@bob:example.org)":   "Alice (@bob:example.org)",
		"@bob:x (@alice:example.org) (@alice:example.org)": "@bob:x (@alice:example.org)",
		" (@alice:example.org)":                            " (@alice:example.org)",
		"@alice:example.org":                               "@alice:example.org",
	}
	for in, want := range cases {
		if got := state.NameBesideUserID(in, uid); got != want {
			t.Errorf("NameBesideUserID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRoomsReplacedByJoinedUpgradeAreHidden(t *testing.T) {
	const (
		oldRoom   = id.RoomID("!old:example.org")
		newRoom   = id.RoomID("!new:example.org")
		pending   = id.RoomID("!pending:example.org")
		elsewhere = id.RoomID("!elsewhere:example.org")
		oldSpace  = id.RoomID("!oldspace:example.org")
		newSpace  = id.RoomID("!newspace:example.org")
		inside    = id.RoomID("!inside:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		// The old room keeps the tombstone's highlight, which no list should show.
		s.Rooms[oldRoom] = &state.Room{ID: oldRoom, Name: "Lounge", ReplacedBy: newRoom, UnreadHighlights: 1, UnreadNotifs: 1}
		s.Rooms[newRoom] = &state.Room{ID: newRoom, Name: "Lounge"}
		// The user has not joined this one's replacement, so it stays listed.
		s.Rooms[pending] = &state.Room{ID: pending, Name: "Pending", ReplacedBy: elsewhere}
		s.Rooms[oldSpace] = &state.Room{ID: oldSpace, Name: "Club", IsSpace: true, ReplacedBy: newSpace}
		s.Rooms[newSpace] = &state.Room{ID: newSpace, Name: "Club", IsSpace: true}
		s.Rooms[inside] = &state.Room{ID: inside, Name: "Inside"}
		s.SpaceEdges[oldSpace] = []id.RoomID{inside, oldRoom}
		s.SpaceEdges[newSpace] = []id.RoomID{inside, newRoom}
		s.RebuildSpacesLocked()

		if !s.HiddenByUpgradeLocked(s.Rooms[oldRoom]) || s.HiddenByUpgradeLocked(s.Rooms[pending]) || s.HiddenByUpgradeLocked(s.Rooms[newRoom]) {
			t.Fatal("only a room whose replacement the user joined should be hidden")
		}
		var rail []id.RoomID
		for _, sp := range s.Spaces {
			if sp.Kind == state.SpaceMatrix {
				rail = append(rail, sp.ID)
			}
			if sp.HasUnread {
				t.Fatalf("rail entry %s is unread from a hidden room", sp.ID)
			}
		}
		if !slices.Equal(rail, []id.RoomID{newSpace}) {
			t.Fatalf("rail spaces = %v, want only the replacement space", rail)
		}
	})

	roomIDs := func(space id.RoomID) []id.RoomID {
		favs, rooms := st.RoomsForSpace(space)
		var out []id.RoomID
		for _, r := range append(favs, rooms...) {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{inside, newRoom, pending}; !slices.Equal(got, want) {
		t.Fatalf("home rooms = %v, want %v", got, want)
	}
	if got, want := roomIDs(newSpace), []id.RoomID{inside, newRoom}; !slices.Equal(got, want) {
		t.Fatalf("space rooms = %v, want %v", got, want)
	}

	// Leaving the replacement brings the old room back.
	st.WithLock(func(s *state.Store) {
		delete(s.Rooms, newRoom)
		s.RebuildSpacesLocked()
	})
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{inside, oldRoom, pending}; !slices.Equal(got, want) {
		t.Fatalf("home rooms after leaving the replacement = %v, want %v", got, want)
	}
}

func TestRoomGroupsHideReplacedSubSpace(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		oldSub = id.RoomID("!oldsub:example.org")
		newSub = id.RoomID("!newsub:example.org")
		room   = id.RoomID("!room:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent", IsSpace: true}
		s.Rooms[oldSub] = &state.Room{ID: oldSub, Name: "Team", IsSpace: true, ReplacedBy: newSub}
		s.Rooms[newSub] = &state.Room{ID: newSub, Name: "Team", IsSpace: true}
		s.Rooms[room] = &state.Room{ID: room, Name: "Room"}
		s.SpaceEdges[parent] = []id.RoomID{oldSub, newSub}
		s.SpaceEdges[oldSub] = []id.RoomID{room}
		s.SpaceEdges[newSub] = []id.RoomID{room}
		s.RebuildSpacesLocked()
	})
	g := st.RoomGroupsForSpace(parent, state.RoomFilter{}, state.RoomOrderActivity)
	if len(g.SubSpaces) != 1 || g.SubSpaces[0].Space.ID != newSub {
		t.Fatalf("sub-spaces = %+v, want only the replacement", g.SubSpaces)
	}
	if len(g.SubSpaces[0].Rooms) != 1 || g.SubSpaces[0].Rooms[0].ID != room {
		t.Fatalf("replacement sub-space rooms = %+v, want [%s]", g.SubSpaces[0].Rooms, room)
	}
}
