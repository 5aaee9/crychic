// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"

	"encoding/json/v2"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const stickyRoom = id.RoomID("!sticky:example.org")

var stickyNow = time.UnixMilli(1_757_920_400_000)

func callMemberEvent(evtID id.EventID, sender id.UserID, memberID, membership string, sent time.Time, encrypted bool) sticky.Event {
	c := rtcwire.Membership{SlotID: rtcwire.ElementSlot, Member: rtcwire.IdentityClaim{ID: memberID, Membership: membership}, StickyKey: memberID}
	if membership == rtcwire.Joined {
		c.Application = &rtcwire.Application{Type: rtcwire.ApplicationCall}
	}
	raw, _ := json.Marshal(c)
	return sticky.Event{
		RoomID: stickyRoom, EventID: evtID, Sender: sender, Type: rtcwire.Stable.Member, Encrypted: encrypted,
		StickyKey: memberID, Content: raw, Timestamp: sent, Duration: time.Hour, ExpiresAt: sent.Add(time.Hour),
	}
}

func TestJoinedCallMembers(t *testing.T) {
	t.Parallel()
	open := callSlotState{id: rtcwire.ElementSlot, exists: true, open: true}
	everyone := func(id.UserID) bool { return true }
	t0 := stickyNow
	alice := callMemberEvent("$a", "@alice:x", "a1", rtcwire.Joined, t0, false)
	bob := callMemberEvent("$b", "@bob:x", "b1", rtcwire.Joined, t0.Add(time.Second), false)
	bobLeft := callMemberEvent("$c", "@bob:x", "b1", rtcwire.Left, t0.Add(2*time.Second), false)

	other := open
	other.id = rtcwire.SpecSlot
	if got := joinedCallMembers([]sticky.Event{alice}, other, false, everyone); len(got) != 0 {
		t.Fatal("membership crossed slot boundary")
	}
	got := joinedCallMembers([]sticky.Event{alice, bob}, open, false, everyone)
	if len(got) != 2 || got[0].Event.Sender != "@alice:x" || got[1].Event.Sender != "@bob:x" {
		t.Fatalf("join: %+v", got)
	}
	if got := joinedCallMembers([]sticky.Event{alice, bob, bobLeft}, open, false, everyone); len(got) != 1 || got[0].Event.Sender != "@alice:x" {
		t.Fatalf("leave: %+v", got)
	}
	// A renewal replaces the earlier event for the same member ID.
	renewed := callMemberEvent("$d", "@alice:x", "a1", rtcwire.Joined, t0.Add(30*time.Minute), false)
	if got := joinedCallMembers([]sticky.Event{alice, renewed}, open, false, everyone); len(got) != 1 || got[0].Event.EventID != "$d" {
		t.Fatalf("renew: %+v", got)
	}
	if got := joinedCallMembers([]sticky.Event{alice}, callSlotState{exists: true}, false, everyone); got != nil {
		t.Fatalf("closed slot: %+v", got)
	}
	if got := joinedCallMembers([]sticky.Event{alice}, open, true, everyone); got != nil {
		t.Fatalf("plain member in encrypted room: %+v", got)
	}
	if got := joinedCallMembers([]sticky.Event{alice}, open, false, func(u id.UserID) bool { return u != "@alice:x" }); got != nil {
		t.Fatalf("sender left the room: %+v", got)
	}
}

func TestRTCTrackerExpiry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var tr rtcTracker
		fired := make(chan struct{}, 1)
		tr.schedule(stickyRoom, time.Now().Add(10*time.Millisecond), func() { fired <- struct{}{} })
		select {
		case <-fired:
		case <-time.After(time.Second):
			t.Fatal("expiry timer did not fire")
		}
		tr.schedule(stickyRoom, time.Now().Add(20*time.Millisecond), func() { t.Error("cleared timer fired") })
		tr.clear()
		time.Sleep(40 * time.Millisecond)
	})
}

func TestMemberJoinAdmitsEarlierStickyCall(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!late:x")
	now := time.Now()
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id, room_type, sorting_timestamp) VALUES ($1, '', $2)", room, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	join := callMemberEvent("$call", "@a:x", "a1", rtcwire.Joined, now.Add(-time.Minute), false)
	if _, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: join.EventID, Sender: join.Sender, Type: join.Type, Timestamp: jsontime.UM(join.Timestamp),
		Content: join.Content, Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	participants := func() int {
		var n int
		s.store.WithRLock(func(st *state.Store) { n = len(st.Calls[room].Participants) })
		return n
	}
	s.loadInitialFromDB(ctx)
	if participants() != 0 {
		t.Fatal("admitted a sender whose membership is unknown")
	}

	key := "@a:x"
	member := &database.Event{RoomID: room, ID: "$m", Sender: "@a:x", Type: event.StateMember.Type, StateKey: &key, Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}")}
	row, err := db.Event.Upsert(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CurrentState.Set(ctx, room, event.StateMember, key, row, "join"); err != nil {
		t.Fatal(err)
	}
	member.RowID = row
	s.refreshCallsAfterSync(ctx, &jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{room: {
		Events: []*database.Event{member},
		State:  map[event.Type]map[string]database.EventRowID{event.StateMember: {key: row}},
	}}})
	if participants() != 1 {
		t.Fatal("membership change did not admit the sticky call member")
	}
}
