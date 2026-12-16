// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
)

// rtcMember is an m.rtc.member event considered joined to a room's call.
type rtcMember struct {
	Event             StickyEvent
	Content           rtcwire.Membership
	RoomStateMultiSFU bool
}

// callSlotState reads a room's m.call slot.
type callSlotState struct {
	id, eventType string
	exists        bool
	open          bool
}

func (c callSlotState) state() state.CallSlot {
	switch {
	case !c.exists:
		return state.CallSlotAbsent
	case c.open:
		return state.CallSlotOpen
	default:
		return state.CallSlotClosed
	}
}

// joinedCallMembers applies the MatrixRTC membership rules to a room's sticky events.
func joinedCallMembers(evts []StickyEvent, slot callSlotState, roomEncrypted bool, inRoom func(id.UserID) bool) []rtcMember {
	if !slot.open {
		return nil
	}
	var out []rtcMember
	for _, e := range CurrentStickyValues(evts) {
		if !rtcwire.IsMember(e.Type) || e.Encrypted != roomEncrypted {
			continue
		}
		c, ok := rtcwire.ParseMember(e.Content)
		if !ok || c.Member.Membership != rtcwire.Joined || c.SlotID != slot.id || c.Application.Type != rtcwire.ApplicationCall {
			continue
		}
		if (c.Member.UserID != "" && c.Member.UserID != e.Sender) || !inRoom(e.Sender) {
			continue
		}
		out = append(out, rtcMember{Event: e, Content: c})
	}
	slices.SortFunc(out, func(a, b rtcMember) int {
		if n := a.Event.Timestamp.Compare(b.Event.Timestamp); n != 0 {
			return n
		}
		return strings.Compare(string(a.Event.EventID), string(b.Event.EventID))
	})
	// A migrating device may publish both spellings. Count its latest claim once.
	latest := make(map[string]int, len(out))
	for i, m := range out {
		key := m.Content.Member.ID
		if prev, ok := latest[key]; ok && (prev < 0 || out[prev].Event.Sender != m.Event.Sender) {
			latest[key] = -1
		} else {
			latest[key] = i
		}
	}
	kept := out[:0]
	for i, m := range out {
		if latest[m.Content.Member.ID] == i {
			kept = append(kept, m)
		}
	}
	return kept
}

// rtcTracker keeps each room's call membership and the timers that expire it.
type rtcTracker struct {
	actions stickyTracker
	mu      sync.Mutex
	members map[id.RoomID][]rtcMember
	expiry  map[id.RoomID]*time.Timer
	// backfilled marks rooms whose memberships were read back this session.
	backfilled map[id.RoomID]bool
}

// startBackfill claims the room's membership backfill, once per session.
func (t *rtcTracker) startBackfill(roomID id.RoomID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.backfilled[roomID] {
		return false
	}
	if t.backfilled == nil {
		t.backfilled = make(map[id.RoomID]bool)
	}
	t.backfilled[roomID] = true
	return true
}

// failBackfill lets a later call retry the room's backfill.
func (t *rtcTracker) failBackfill(roomID id.RoomID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.backfilled, roomID)
}

func (t *rtcTracker) set(roomID id.RoomID, members []rtcMember) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.members == nil {
		t.members = make(map[id.RoomID][]rtcMember)
	}
	if len(members) == 0 {
		delete(t.members, roomID)
		return
	}
	t.members[roomID] = members
}

func (t *rtcTracker) get(roomID id.RoomID) []rtcMember {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.members[roomID])
}

// schedule runs fn when the earliest sticky membership in the room expires.
func (t *rtcTracker) schedule(roomID id.RoomID, at time.Time, fn func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.expiry[roomID]; old != nil {
		old.Stop()
		delete(t.expiry, roomID)
	}
	if at.IsZero() {
		return
	}
	if t.expiry == nil {
		t.expiry = make(map[id.RoomID]*time.Timer)
	}
	t.expiry[roomID] = time.AfterFunc(time.Until(at), fn)
}

func (t *rtcTracker) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, timer := range t.expiry {
		timer.Stop()
	}
	t.members, t.expiry, t.backfilled = nil, nil, nil
	t.actions.clear()
}

// rtcSyncRooms lists the rooms whose call state a sync may have changed.
func rtcSyncRooms(syncEvt *jsoncmd.SyncComplete, tracked func(id.RoomID) bool) []id.RoomID {
	var out []id.RoomID
	for roomID, sr := range syncEvt.Rooms {
		if sr == nil {
			continue
		}
		touched := len(sr.Sticky) > 0
		known := tracked(roomID)
		for _, evt := range sr.Events {
			if touched {
				break
			}
			if evt == nil {
				continue
			}
			touched = evt.Type == rtcwire.RoomStateEvent || callAction(evt) || stickyDurationOf(evt) > 0 || rtcwire.IsSlot(evt.Type) ||
				known && (evt.Type == event.StateMember.Type || evt.Type == event.StateEncryption.Type)
		}
		if touched {
			out = append(out, roomID)
		}
	}
	out = append(out, syncEvt.LeftRooms...)
	return out
}

// A slot's state key is opaque. Never let an open sibling authorize a closed slot.
func (s *Service) roomCallSlot(ctx context.Context, roomID id.RoomID, encrypted bool, evts []StickyEvent) (callSlotState, []rtcMember) {
	slot, members, _ := s.roomCallSlotState(ctx, roomID, encrypted, evts)
	return slot, members
}

func (s *Service) roomCallSlotState(ctx context.Context, roomID id.RoomID, encrypted bool, evts []StickyEvent) (callSlotState, []rtcMember, map[id.UserID]time.Time) {
	active := s.ActiveCall()
	pinnedSticky := active != nil && active.RoomID == roomID && !active.UsesRoomState()
	inRoom := func(uid id.UserID) bool { return s.isJoinedMember(ctx, roomID, uid) }
	var selected callSlotState
	var members []rtcMember
	consider := func(slot callSlotState, joined []rtcMember) {
		betterMembers := len(joined) > 0 && (len(members) == 0 || joined[0].Event.Timestamp.Before(members[0].Event.Timestamp))
		if !selected.exists && !selected.open ||
			len(members) == 0 && (slot.open && !selected.open || slot.exists && !selected.exists) ||
			betterMembers {
			selected, members = slot, joined
		}
	}
	for _, slotID := range []string{rtcwire.ElementSlot, rtcwire.SpecSlot} {
		if pinnedSticky && active.slot.id != slotID {
			continue
		}
		foundState := false
		for _, typ := range []string{rtcwire.Stable.Slot, rtcwire.Unstable.Slot} {
			if pinnedSticky && active.slot.eventType != "" && active.slot.eventType != typ {
				continue
			}
			evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.Type{Type: typ, Class: event.StateEventType}, slotID)
			if err != nil || evt == nil {
				continue
			}
			foundState = true
			var content rtcwire.Slot
			slot := callSlotState{id: slotID, eventType: typ, exists: true}
			slot.open = json.Unmarshal(evt.Content, &content) == nil && content.OpenFor(rtcwire.ApplicationCall, encrypted)
			consider(slot, joinedCallMembers(evts, slot, encrypted, inRoom))
			// Stable state supersedes its unstable spelling, including explicit closure.
			break
		}
		if !foundState {
			// compat(element-call): Element Call sticky mode may join without creating an m.rtc.slot state event.
			implicit := callSlotState{id: slotID, open: true}
			if joined := joinedCallMembers(evts, implicit, encrypted, inRoom); len(joined) > 0 {
				consider(implicit, joined)
			} else if pinnedSticky && active.slot.eventType == "" {
				selected = implicit
			}
		}
	}
	// A running call never switches signaling or media identities on sync.
	if active != nil && active.RoomID == roomID && !active.UsesRoomState() {
		return selected, members, nil
	}
	legacy, leftAt, err := s.roomStateCall(ctx, roomID)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to read room call members")
		return selected, members, nil
	}
	if active != nil && active.RoomID == roomID || len(legacy) > 0 && len(members) == 0 {
		return roomStateSlot(), legacy, leftAt
	}
	return selected, members, leftAt
}

func (s *Service) isJoinedMember(ctx context.Context, roomID id.RoomID, userID id.UserID) bool {
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(userID))
	return err == nil && evt != nil && gjson.GetBytes(evt.Content, "membership").Str == string(event.MembershipJoin)
}

// RoomIsEncrypted reports whether the room uses end-to-end encryption.
func (s *Service) RoomIsEncrypted(roomID id.RoomID) bool { return s.roomIsEncrypted(roomID) }

// RoomDMUser is the other user of a direct chat, or "" for any other room.
func (s *Service) RoomDMUser(roomID id.RoomID) id.UserID {
	var dm id.UserID
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			dm = r.DMUserID
		}
	})
	return dm
}

// MemberDisplayName is userID's display name in roomID, or "" when unknown.
func (s *Service) MemberDisplayName(roomID id.RoomID, userID id.UserID) string {
	if name := s.resolveMemberName(roomID, userID); name != string(userID) {
		return name
	}
	return ""
}

// SelfUserID is the account's user ID.
func (s *Service) SelfUserID() id.UserID { return s.selfUserID() }

func (s *Service) roomIsEncrypted(roomID id.RoomID) bool {
	var enc bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			enc = r.IsEncrypted
		}
	})
	return enc
}

// refreshRoomCall recomputes a room's call membership and publishes it.
func (s *Service) refreshRoomCall(ctx context.Context, roomID id.RoomID) {
	if s.client == nil || s.client.DB == nil {
		return
	}
	var room bool
	s.store.WithRLock(func(st *state.Store) { _, room = st.Rooms[roomID] })
	if !room {
		s.rtc.actions.dropRoom(roomID)
		s.rtc.set(roomID, nil)
		if c := s.ActiveCall(); c != nil && c.RoomID == roomID {
			c.closedOnce.Do(func() { close(c.SlotClosed) })
		}
		s.rtc.schedule(roomID, time.Time{}, nil)
		s.publishRoomCall(roomID, state.RoomCall{})
		s.publishIncomingCall(roomID, callInvite{}, false)
		return
	}
	encrypted := s.roomIsEncrypted(roomID)
	evts, err := s.StickyEvents(ctx, roomID)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to read call memberships")
		return
	}
	slot, members, roomStateLeaves := s.roomCallSlotState(ctx, roomID, encrypted, evts)
	s.rtc.set(roomID, members)
	s.retryHeldMesh(ctx, roomID)
	if slot.exists && !slot.open {
		if c := s.ActiveCall(); c != nil && c.RoomID == roomID && c.slot.id == slot.id && c.slot.eventType == slot.eventType {
			c.closedOnce.Do(func() { close(c.SlotClosed) })
		}
	}

	now := s.sticky.clock()
	evts = append(evts, s.rtc.actions.active(roomID, now)...)
	target := slot.id
	cur := CurrentStickyValues(evts)
	if slot.eventType == rtcwire.RoomStateEvent {
		target = rtcwire.ElementSlot
		for k, e := range cur {
			if rtcwire.IsMember(e.Type) {
				delete(cur, k)
			}
		}
	}
	acts := collectRTCActs(cur, now, target, encrypted, members...)
	for sender, at := range roomStateLeaves {
		if at.After(acts.leftAt[sender]) {
			acts.leftAt[sender] = at
		}
	}
	if slot.eventType == rtcwire.RoomStateEvent {
		acts.invites = slices.DeleteFunc(acts.invites, func(i callInvite) bool { return !acts.joined[i.Event.Sender] })
	}
	if !slot.open {
		acts.invites = nil
	}
	self := s.selfUserID()
	inv, incoming := acts.incomingInvite(self, s.canNotifyRoom(ctx, roomID))
	s.publishIncomingCall(roomID, inv, incoming)

	next := acts.nextInviteChange()
	for _, m := range members {
		if next.IsZero() || m.Event.ExpiresAt.Before(next) {
			next = m.Event.ExpiresAt
		}
	}
	for _, e := range evts {
		if rtcwire.IsMember(e.Type) || e.Type == rtcwire.InviteType || e.Type == rtcwire.DeclineType || e.Encrypted && e.Content == nil {
			if next.IsZero() || e.ExpiresAt.Before(next) {
				next = e.ExpiresAt
			}
		}
	}
	s.rtc.schedule(roomID, next, func() {
		s.refreshRoomCall(context.Background(), roomID)
		s.notify()
	})

	call := state.RoomCall{Slot: slot.state()}
	call.Ringing, call.DeclinedBy = acts.outgoingInvite(self)
	for _, m := range members {
		name := s.resolveMemberName(roomID, m.Event.Sender)
		call.Participants = append(call.Participants, state.CallParticipant{
			UserID:    m.Event.Sender,
			MemberID:  m.Content.Member.ID,
			Name:      name,
			AvatarMXC: s.resolveMemberAvatar(roomID, m.Event.Sender),
			ColorIdx:  state.ColorIndexFor(string(m.Event.Sender)),
			Own:       m.Event.Sender == self,
			JoinedAt:  m.Event.Timestamp,
		})
	}
	s.publishRoomCall(roomID, call)
}

// CallMember is a member joined to a call, with the SFU it publishes on, if any.
type CallMember struct {
	UserID   id.UserID
	DeviceID id.DeviceID
	MemberID string
	SFU      CallSFU
	// FullMesh is set when the member publishes over MSC4575 full mesh.
	FullMesh bool
}

// CallMembers returns the joined members.
func (s *Service) CallMembers(roomID id.RoomID) []CallMember {
	var out []CallMember
	for _, m := range s.rtc.get(roomID) {
		cm := CallMember{UserID: m.Event.Sender, DeviceID: m.Content.Member.DeviceID, MemberID: m.Content.Member.ID}
		if t, ok := m.Content.LiveKitTransport(); ok {
			cm.SFU = memberSFU(m.Event.Sender, t)
		}
		_, cm.FullMesh = m.Content.FullMeshDevice()
		out = append(out, cm)
	}
	return out
}

func (s *Service) publishRoomCall(roomID id.RoomID, call state.RoomCall) {
	var changed bool
	defer func() {
		if changed {
			s.callChanged(roomID)
		}
	}()
	s.store.WithLock(func(st *state.Store) {
		prev, had := st.Calls[roomID]
		if call.Slot == state.CallSlotAbsent && !call.Ongoing() {
			if !had {
				return
			}
			delete(st.Calls, roomID)
		} else {
			if had && roomCallEqual(prev, call) {
				return
			}
			st.Calls[roomID] = call
		}
		st.CallsRev++
		changed = true
	})
}

func roomCallEqual(a, b state.RoomCall) bool {
	return a.Slot == b.Slot && a.Ringing == b.Ringing &&
		slices.Equal(a.Participants, b.Participants) && slices.Equal(a.DeclinedBy, b.DeclinedBy)
}

// publishIncomingCall records the room's active invite for the incoming-call UI.
func (s *Service) publishIncomingCall(roomID id.RoomID, inv callInvite, ok bool) {
	var in state.IncomingCall
	if ok {
		var muted bool
		s.store.WithRLock(func(st *state.Store) {
			r := st.Rooms[roomID]
			if r == nil {
				ok = false
				return
			}
			muted = r.NotifyLevel == state.RoomNotifyMute
			in = state.IncomingCall{RoomID: roomID, InviteID: inv.Event.EventID, Sender: inv.Event.Sender, RoomName: r.Name, IsDM: r.DMUserID != "", Until: inv.ActiveUntil}
		})
		ok = ok && !muted && s.prefs.AcceptsNotification(string(roomID), in.IsDM)
		in.Name = s.resolveMemberName(roomID, inv.Event.Sender)
		in.AvatarMXC = s.resolveMemberAvatar(roomID, inv.Event.Sender)
		in.Ring = in.IsDM && (inv.Content.NotificationType == "" || inv.Content.NotificationType == rtcwire.Ring)
	}
	var announce, dismiss bool
	s.store.WithLock(func(st *state.Store) {
		prev, had := st.IncomingCalls[roomID]
		switch {
		case ok && had && prev == in:
			return
		case ok:
			st.IncomingCalls[roomID] = in
			announce = !had || prev.InviteID != in.InviteID
		case had:
			delete(st.IncomingCalls, roomID)
			dismiss = true
		default:
			return
		}
		st.CallsRev++
	})
	if announce {
		s.notifications.show(Notification{
			RoomID:    roomID,
			RoomName:  in.RoomName,
			IsDM:      in.IsDM,
			IsCall:    true,
			Sender:    in.Name,
			AvatarMXC: in.AvatarMXC,
			Sound:     in.Ring,
		})
	} else if dismiss {
		s.notifications.dismiss(roomID)
	}
}

// refreshCallsAfterSync recomputes the call state of the rooms a sync touched.
func (s *Service) refreshCallsAfterSync(ctx context.Context, syncEvt *jsoncmd.SyncComplete) {
	if syncEvt.ClearState {
		s.rtc.clear()
		s.store.WithLock(func(st *state.Store) {
			clear(st.Calls)
			st.CallsRev++
		})
	}
	tracked := func(roomID id.RoomID) bool {
		var ok bool
		s.store.WithRLock(func(st *state.Store) {
			_, inCalls := st.Calls[roomID]
			_, inIncoming := st.IncomingCalls[roomID]
			ok = inCalls || inIncoming
		})
		return ok
	}
	for _, roomID := range rtcSyncRooms(syncEvt, tracked) {
		if sr := syncEvt.Rooms[roomID]; sr != nil {
			s.trackCallActions(roomID, sr.Events)
		}
		s.refreshRoomCall(ctx, roomID)
	}
}

// refreshCallsAfterDecrypt recomputes rooms whose sticky events were just decrypted.
func (s *Service) refreshCallsAfterDecrypt(ctx context.Context, roomID id.RoomID, evts []*database.Event) {
	if slices.ContainsFunc(evts, func(evt *database.Event) bool {
		return callAction(evt) || evt != nil && stickyDurationOf(evt) > 0
	}) {
		s.trackCallActions(roomID, evts)
		s.refreshRoomCall(ctx, roomID)
	}
}

func roomStateSlot() callSlotState {
	return callSlotState{eventType: rtcwire.RoomStateEvent, exists: true, open: true}
}
