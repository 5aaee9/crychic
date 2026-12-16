// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"encoding/json/v2"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func callMemberEvent(evtID id.EventID, sender id.UserID, memberID, membership string, sent time.Time, encrypted bool) StickyEvent {
	c := rtcwire.Membership{SlotID: rtcwire.ElementSlot, Member: rtcwire.IdentityClaim{ID: memberID, Membership: membership}, StickyKey: memberID}
	if membership == rtcwire.Joined {
		c.Application = &rtcwire.Application{Type: rtcwire.ApplicationCall}
	}
	raw, _ := json.Marshal(c)
	return StickyEvent{
		RoomID: stickyRoom, EventID: evtID, Sender: sender, Type: rtcwire.Stable.Member, Encrypted: encrypted,
		StickyKey: memberID, Content: raw, Timestamp: sent, Duration: time.Hour, ExpiresAt: sent.Add(time.Hour),
	}
}

func TestJoinedCallMembers(t *testing.T) {
	open := callSlotState{id: rtcwire.ElementSlot, exists: true, open: true}
	everyone := func(id.UserID) bool { return true }
	t0 := stickyNow
	alice := callMemberEvent("$a", "@alice:x", "a1", rtcwire.Joined, t0, false)
	bob := callMemberEvent("$b", "@bob:x", "b1", rtcwire.Joined, t0.Add(time.Second), false)
	bobLeft := callMemberEvent("$c", "@bob:x", "b1", rtcwire.Left, t0.Add(2*time.Second), false)

	other := open
	other.id = rtcwire.SpecSlot
	if got := joinedCallMembers([]StickyEvent{alice}, other, false, everyone); len(got) != 0 {
		t.Fatal("membership crossed slot boundary")
	}
	got := joinedCallMembers([]StickyEvent{alice, bob}, open, false, everyone)
	if len(got) != 2 || got[0].Event.Sender != "@alice:x" || got[1].Event.Sender != "@bob:x" {
		t.Fatalf("join: %+v", got)
	}
	if got := joinedCallMembers([]StickyEvent{alice, bob, bobLeft}, open, false, everyone); len(got) != 1 || got[0].Event.Sender != "@alice:x" {
		t.Fatalf("leave: %+v", got)
	}
	// A renewal replaces the earlier event for the same member ID.
	renewed := callMemberEvent("$d", "@alice:x", "a1", rtcwire.Joined, t0.Add(30*time.Minute), false)
	if got := joinedCallMembers([]StickyEvent{alice, renewed}, open, false, everyone); len(got) != 1 || got[0].Event.EventID != "$d" {
		t.Fatalf("renew: %+v", got)
	}
	if got := joinedCallMembers([]StickyEvent{alice}, callSlotState{exists: true}, false, everyone); got != nil {
		t.Fatalf("closed slot: %+v", got)
	}
	if got := joinedCallMembers([]StickyEvent{alice}, open, true, everyone); got != nil {
		t.Fatalf("plain member in encrypted room: %+v", got)
	}
	if got := joinedCallMembers([]StickyEvent{alice}, open, false, func(u id.UserID) bool { return u != "@alice:x" }); got != nil {
		t.Fatalf("sender left the room: %+v", got)
	}
}

func TestRTCTrackerExpiry(t *testing.T) {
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
}
