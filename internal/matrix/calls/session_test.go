// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

import (
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"

	"encoding/json/v2"
	"testing"
	"testing/synctest"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const stickyRoom = id.RoomID("!sticky:example.org")

var stickyNow = time.UnixMilli(1_757_920_400_000)

func callMemberEvent(evtID id.EventID, sender id.UserID, memberID string, membership event.RTCMembership, sent time.Time, encrypted bool) sticky.Event {
	c := rtcwire.Membership{SlotID: rtcwire.ElementSlot, Member: rtcwire.IdentityClaim{ID: memberID, Membership: membership}, StickyKey: memberID}
	if membership == event.RTCMembershipJoin {
		c.Application = &event.RTCApplication{Type: event.RTCApplicationCall}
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
	alice := callMemberEvent("$a", "@alice:x", "a1", event.RTCMembershipJoin, t0, false)
	bob := callMemberEvent("$b", "@bob:x", "b1", event.RTCMembershipJoin, t0.Add(time.Second), false)
	bobLeft := callMemberEvent("$c", "@bob:x", "b1", event.RTCMembershipLeave, t0.Add(2*time.Second), false)

	other := open
	other.id = event.RTCCallSlotID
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
	renewed := callMemberEvent("$d", "@alice:x", "a1", event.RTCMembershipJoin, t0.Add(30*time.Minute), false)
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
