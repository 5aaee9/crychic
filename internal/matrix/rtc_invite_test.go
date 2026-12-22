// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"
	"encoding/json/jsontext"

	"encoding/json/v2"
	"slices"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func inviteEvent(evtID id.EventID, sender id.UserID, sent time.Time, mentions event.Mentions) sticky.Event {
	raw, _ := json.Marshal(rtcwire.Invite{SlotID: rtcwire.ElementSlot, SenderTS: sent.UnixMilli(), Lifetime: 90_000, Mentions: &mentions, StickyKey: rtcwire.ElementSlot})
	return sticky.Event{EventID: evtID, Sender: sender, Type: rtcwire.InviteType, StickyKey: rtcwire.ElementSlot, Content: raw, Timestamp: sent, Duration: callInviteSticky, ExpiresAt: sent.Add(callInviteSticky)}
}

func declineEvent(evtID id.EventID, sender id.UserID, invite id.EventID, sent time.Time) sticky.Event {
	raw, _ := json.Marshal(rtcwire.Decline{RelatesTo: event.RelatesTo{Type: event.RelReference, EventID: invite}, StickyKey: string(invite)})
	return sticky.Event{EventID: evtID, Sender: sender, Type: rtcwire.DeclineType, StickyKey: string(invite), Content: raw, Timestamp: sent, Duration: callInviteSticky}
}

func TestIncomingInvite(t *testing.T) {
	t.Parallel()
	const me, bob = id.UserID("@me:x"), id.UserID("@bob:x")
	t0 := stickyNow
	noRoom := func(id.UserID) bool { return false }
	invite := inviteEvent("$i", bob, t0, event.Mentions{UserIDs: []id.UserID{me}})
	acts := func(now time.Time, evts ...sticky.Event) rtcActs {
		return collectRTCActs(sticky.Current(evts), now, rtcwire.ElementSlot, false)
	}

	if inv, ok := acts(t0.Add(time.Second), invite).incomingInvite(me, noRoom); !ok || inv.Event.EventID != "$i" || !inv.ActiveUntil.Equal(t0.Add(90*time.Second)) {
		t.Fatalf("active invite: %+v %v", inv, ok)
	}
	if _, ok := acts(t0.Add(91*time.Second), invite).incomingInvite(me, noRoom); ok {
		t.Fatal("expired invite active")
	}
	if _, ok := acts(t0.Add(time.Second), invite, declineEvent("$d", me, "$i", t0.Add(time.Second))).incomingInvite(me, noRoom); ok {
		t.Fatal("declined invite active")
	}
	if _, ok := acts(t0.Add(time.Second), invite, callMemberEvent("$j", me, "m", rtcwire.Joined, t0, false)).incomingInvite(me, noRoom); ok {
		t.Fatal("joined user still invited")
	}
	// A leave from before the invite does not count as acting on it.
	if _, ok := acts(t0.Add(time.Second), invite, callMemberEvent("$l", me, "m", rtcwire.Left, t0.Add(-time.Minute), false)).incomingInvite(me, noRoom); !ok {
		t.Fatal("earlier leave cancelled the invite")
	}
	// Sender leaving at or after the invite dismisses it unless another device stays joined.
	if _, ok := acts(t0.Add(time.Second), invite, callMemberEvent("$sl", bob, "b1", rtcwire.Left, t0, false)).incomingInvite(me, noRoom); ok {
		t.Fatal("sender hangup kept invite active")
	}
	if _, ok := acts(t0.Add(time.Second), invite, callMemberEvent("$sl", bob, "b1", rtcwire.Left, t0.Add(time.Second), false), callMemberEvent("$sj", bob, "b2", rtcwire.Joined, t0, false)).incomingInvite(me, noRoom); !ok {
		t.Fatal("sender second joined device dismissed invite")
	}
	if _, ok := acts(t0.Add(time.Second), invite).incomingInvite(bob, noRoom); ok {
		t.Fatal("sender invited by own invite")
	}
	room := inviteEvent("$r", bob, t0, event.Mentions{Room: true})
	if _, ok := acts(t0.Add(time.Second), room).incomingInvite(me, noRoom); ok {
		t.Fatal("room invite from a sender without room notification power")
	}
	if _, ok := acts(t0.Add(time.Second), room).incomingInvite(me, func(id.UserID) bool { return true }); !ok {
		t.Fatal("room invite ignored")
	}
	// A sender_ts in the future is measured from origin_server_ts.
	future := inviteEvent("$f", bob, t0, event.Mentions{UserIDs: []id.UserID{me}})
	raw, _ := json.Marshal(rtcwire.Invite{SlotID: rtcwire.ElementSlot, SenderTS: t0.Add(time.Hour).UnixMilli(), Lifetime: 10 * 60_000, Mentions: &event.Mentions{UserIDs: []id.UserID{me}}, StickyKey: rtcwire.ElementSlot})
	future.Content = raw
	if inv, ok := acts(t0, future).incomingInvite(me, noRoom); !ok || !inv.ActiveUntil.Equal(t0.Add(callInviteMaxLifetime)) {
		t.Fatalf("future invite: %+v", inv)
	}
}

func TestOutgoingInvite(t *testing.T) {
	t.Parallel()
	const me, bob = id.UserID("@me:x"), id.UserID("@bob:x")
	t0 := stickyNow
	invite := inviteEvent("$i", me, t0, event.Mentions{UserIDs: []id.UserID{bob}})
	acts := func(evts ...sticky.Event) rtcActs {
		return collectRTCActs(sticky.Current(evts), t0.Add(time.Second), rtcwire.ElementSlot, false)
	}
	if ringing, _ := acts(invite).outgoingInvite(me); !ringing {
		t.Fatal("not ringing")
	}
	if ringing, declined := acts(invite, declineEvent("$d", bob, "$i", t0)).outgoingInvite(me); ringing || !slices.Equal(declined, []id.UserID{bob}) {
		t.Fatalf("declined: %v %v", ringing, declined)
	}
	if ringing, _ := acts(invite, callMemberEvent("$j", bob, "b", rtcwire.Joined, t0, false)).outgoingInvite(me); ringing {
		t.Fatal("still ringing after answer")
	}
	room := inviteEvent("$r", me, t0, event.Mentions{Room: true})
	if ringing, _ := acts(room, callMemberEvent("$j", bob, "b", rtcwire.Joined, t0, false)).outgoingInvite(me); ringing {
		t.Fatal("room invite still ringing after someone joined")
	}
}

func TestPublishIncomingCall(t *testing.T) {
	t.Parallel()
	rec := newRecordedNotifications()
	s := &Service{store: state.NewStore(), notifications: newNotificationQueue()}
	s.initFeatures()
	s.SetNotificationHandler(rec)
	const dm, muted = id.RoomID("!dm:x"), id.RoomID("!muted:x")
	s.store.WithLock(func(st *state.Store) {
		st.Rooms[dm] = &state.Room{ID: dm, Name: "Bob", DMUserID: "@bob:x"}
		st.Rooms[muted] = &state.Room{ID: muted, Name: "Loud", NotifyLevel: state.RoomNotifyMute}
	})
	inv := callInvite{Event: sticky.Event{EventID: "$i", Sender: "@bob:x"}, ActiveUntil: stickyNow}
	s.calls.publishIncomingCall(dm, inv, true)
	if n := rec.next(t); !n.IsCall || !n.Sound || n.RoomID != dm {
		t.Fatalf("notification %+v", n)
	}
	// The same invite again announces nothing.
	s.calls.publishIncomingCall(dm, inv, true)
	select {
	case n := <-rec.shown:
		t.Fatalf("repeated %+v", n)
	default:
	}
	s.calls.publishIncomingCall(muted, inv, true)
	if _, ok := s.store.IncomingCalls[muted]; ok {
		t.Fatal("muted room rings")
	}
	s.calls.publishIncomingCall(dm, callInvite{}, false)
	if _, ok := s.store.IncomingCalls[dm]; ok {
		t.Fatal("inactive invite kept")
	}
	if got := <-rec.dismissed; got != dm {
		t.Fatalf("dismissed %s", got)
	}
}

func TestCallInviteStatusLine(t *testing.T) {
	t.Parallel()
	s := &Service{store: state.NewStore()}
	raw, _ := json.Marshal(rtcwire.Invite{SlotID: rtcwire.ElementSlot, SenderTS: 1, Lifetime: 90_000, Mentions: &event.Mentions{Room: true}, StickyKey: rtcwire.ElementSlot})
	m := s.convertEvent(&database.Event{ID: "$i", Type: rtcwire.InviteType, Content: raw, Sender: "@a:x"})
	if m == nil || !m.IsStatus || m.StatusKind != state.StatusCallStarted {
		t.Fatalf("invite: %+v", m)
	}
	if s.convertEvent(&database.Event{ID: "$w", Type: rtcwire.InviteType, Content: jsontext.Value(`{"sticky_key":"m.call#room"}`), Sender: "@a:x"}) != nil {
		t.Fatal("withdrawal shown")
	}
}

func TestReferenceInviteRequiresCurrentSenderMembership(t *testing.T) {
	t.Parallel()
	now := stickyNow
	c := rtcwire.NewInvite("", &event.Mentions{Room: true}, now)
	c.RelatesTo = &event.RelatesTo{Type: event.RelReference, EventID: "$join"}
	raw, _ := json.Marshal(c)
	invite := sticky.Event{Sender: "@alice:x", Type: rtcwire.InviteType, StickyKey: "$invite", Content: raw, Timestamp: now}
	m := rtcMember{Event: sticky.Event{Sender: invite.Sender, EventID: "$join"}}
	accepted := func() bool {
		a := collectRTCActs(sticky.Current([]sticky.Event{invite}), now, rtcwire.ElementSlot, false, m)
		return len(a.invites) == 1
	}
	if !accepted() {
		t.Fatal("ignored current membership")
	}
	m.Event.Sender = "@bob:x"
	if accepted() {
		t.Fatal("accepted another sender's member")
	}
	m.Event.Sender = invite.Sender
	m.Event.EventID = "$other"
	if accepted() {
		t.Fatal("accepted stale membership")
	}
}
