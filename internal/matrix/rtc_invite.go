// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"context"
	"crychic/internal/hicli/database"
	"slices"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	callInviteMaxLifetime = 2 * time.Minute
	// callInviteSticky keeps invites, withdrawals and declines sticky for the invite lifetime.
	callInviteSticky = 3 * time.Minute
)

type callInvite struct {
	Event       StickyEvent
	Content     rtcwire.Invite
	ActiveUntil time.Time
}

// inviteActiveUntil measures the lifetime from sender_ts, or from the event time.
func inviteActiveUntil(e StickyEvent, c rtcwire.Invite) time.Time {
	start := time.UnixMilli(c.SenderTS)
	if start.After(e.Timestamp) {
		start = e.Timestamp
	}
	return start.Add(time.Duration(min(c.Lifetime, callInviteMaxLifetime.Milliseconds())) * time.Millisecond)
}

// rtcActs is each user's join, leave, decline and invite state for one call.
type rtcActs struct {
	joined   map[id.UserID]bool
	leftAt   map[id.UserID]time.Time
	declined map[id.UserID]map[id.EventID]bool
	invites  []callInvite
}

func collectRTCActs(cur map[StickyMapKey]StickyEvent, now time.Time, slotID string, encrypted bool, members ...rtcMember) rtcActs {
	acts := rtcActs{joined: map[id.UserID]bool{}, leftAt: map[id.UserID]time.Time{}, declined: map[id.UserID]map[id.EventID]bool{}}
	for _, m := range members {
		acts.joined[m.Event.Sender] = true
	}
	for _, e := range cur {
		if e.Encrypted != encrypted {
			continue
		}
		switch {
		case rtcwire.IsMember(e.Type):
			c, ok := rtcwire.ParseMember(e.Content)
			if !ok || c.SlotID != slotID {
				continue
			}
			if c.Member.Membership == rtcwire.Joined {
				acts.joined[e.Sender] = true
			} else if e.Timestamp.After(acts.leftAt[e.Sender]) {
				acts.leftAt[e.Sender] = e.Timestamp
			}
		case e.Type == rtcwire.DeclineType:
			c, ok := rtcwire.ParseDecline(e.Content)
			if !ok {
				continue
			}
			if acts.declined[e.Sender] == nil {
				acts.declined[e.Sender] = map[id.EventID]bool{}
			}
			acts.declined[e.Sender][c.RelatesTo.EventID] = true
		case e.Type == rtcwire.InviteType:
			c, ok := rtcwire.ParseInvite(e.Content)
			if !ok || c.Withdrawn() {
				continue
			}
			if c.SlotID == "" {
				if !slices.ContainsFunc(members, func(m rtcMember) bool { return m.Event.Sender == e.Sender && m.Event.EventID == c.RelatesTo.EventID }) {
					continue
				}
			} else if c.SlotID != slotID {
				continue
			}
			if until := inviteActiveUntil(e, c); until.After(now) {
				acts.invites = append(acts.invites, callInvite{Event: e, Content: c, ActiveUntil: until})
			}
		}
	}
	slices.SortFunc(acts.invites, func(a, b callInvite) int { return a.Event.Timestamp.Compare(b.Event.Timestamp) })
	return acts
}

// actedOn reports whether user joined, declined, or left after inv.
func (a rtcActs) actedOn(user id.UserID, inv callInvite) bool {
	return a.joined[user] || a.declined[user][inv.Event.EventID] || a.leftAt[user].After(inv.Event.Timestamp)
}

func targets(inv callInvite, user id.UserID, canNotifyRoom func(id.UserID) bool) bool {
	if inv.Event.Sender == user {
		return false
	}
	return slices.Contains(inv.Content.Mentions.UserIDs, user) || inv.Content.Mentions.Room && canNotifyRoom(inv.Event.Sender)
}

// senderLeft reports whether the invite's sender left at or after sending it
// and has no remaining joined device in the call.
func (a rtcActs) senderLeft(inv callInvite) bool {
	if a.joined[inv.Event.Sender] {
		return false
	}
	at := a.leftAt[inv.Event.Sender]
	return !at.IsZero() && !at.Before(inv.Event.Timestamp)
}

// incomingInvite returns the earliest active invite aimed at self.
func (a rtcActs) incomingInvite(self id.UserID, canNotifyRoom func(id.UserID) bool) (callInvite, bool) {
	for _, inv := range a.invites {
		if !a.senderLeft(inv) && targets(inv, self, canNotifyRoom) && !a.actedOn(self, inv) {
			return inv, true
		}
	}
	return callInvite{}, false
}

// outgoingInvite reports whether self's invite still waits for someone to join or decline.
func (a rtcActs) outgoingInvite(self id.UserID) (ringing bool, declinedBy []id.UserID) {
	for _, inv := range a.invites {
		if inv.Event.Sender != self {
			continue
		}
		if inv.Content.Mentions.Room {
			for u := range a.joined {
				if u != self {
					return false, nil
				}
			}
			return true, nil
		}
		for _, u := range inv.Content.Mentions.UserIDs {
			switch {
			case a.declined[u][inv.Event.EventID]:
				declinedBy = append(declinedBy, u)
			case !a.actedOn(u, inv):
				ringing = true
			}
		}
		return ringing, declinedBy
	}
	return false, nil
}

// nextInviteChange is when the soonest active invite runs out.
func (a rtcActs) nextInviteChange() time.Time {
	var next time.Time
	for _, inv := range a.invites {
		if next.IsZero() || inv.ActiveUntil.Before(next) {
			next = inv.ActiveUntil
		}
	}
	return next
}

func (s *Service) canNotifyRoom(ctx context.Context, roomID id.RoomID) func(id.UserID) bool {
	pl := s.roomPowerLevels(ctx, roomID)
	return func(u id.UserID) bool {
		return pl != nil && pl.GetUserLevel(u) >= pl.Notifications.Room()
	}
}

// InviteToCall rings the room's members about this account's call.
func (s *Service) InviteToCall(ctx context.Context, c *CallSession) error {
	roomID := c.RoomID
	dm := s.RoomDMUser(roomID)
	mentions := &event.Mentions{}
	switch {
	case dm != "":
		mentions.UserIDs = []id.UserID{dm}
	case s.canNotifyRoom(ctx, roomID)(s.selfUserID()):
		mentions.Room = true
	default:
		return nil
	}
	return s.sendCallNotification(ctx, c, mentions)
}

func (s *Service) sendCallNotification(ctx context.Context, c *CallSession, mentions *event.Mentions) error {
	slotID := c.slot.id
	if c.UsesRoomState() {
		if mentions == nil {
			return nil
		} // The empty state event ends ringing on Room State clients.
		slotID = rtcwire.ElementSlot
	}
	content := rtcwire.NewInvite(slotID, mentions, time.Now())
	if mentions != nil {
		c.mu.Lock()
		parent := c.memberEvent
		c.mu.Unlock()
		if parent != "" {
			content.RelatesTo = &event.RelatesTo{Type: event.RelReference, EventID: parent}
		}
	}
	return s.sendCallAction(ctx, c.RoomID, rtcwire.InviteType, &content)
}

// WithdrawCallInvite takes back this account's invite to the room's call.
func (s *Service) WithdrawCallInvite(ctx context.Context, c *CallSession) error {
	return s.sendCallNotification(ctx, c, nil)
}

// DeclineCall declines the invite inviteID to the room's call.
func (s *Service) DeclineCall(ctx context.Context, roomID id.RoomID, inviteID id.EventID) error {
	content := rtcwire.NewDecline(inviteID)
	return s.sendCallAction(ctx, roomID, rtcwire.DeclineType, &content)
}

func (s *Service) sendCallAction(ctx context.Context, roomID id.RoomID, kind string, content any) error {
	var err error
	if s.serverSticky() {
		_, err = s.SendStickyEvent(ctx, roomID, kind, content, callInviteSticky)
	} else {
		_, err = s.sendPlainMessage(ctx, roomID, kind, content)
	}
	return err
}

// sendPlainMessage sends a message event, encrypted in an encrypted room,
// where a homeserver without sticky events cannot send a sticky one.
func (s *Service) sendPlainMessage(ctx context.Context, roomID id.RoomID, kind string, content any) (id.EventID, error) {
	typ, payload, err := s.encryptForRoom(ctx, roomID, event.Type{Type: kind, Class: event.MessageEventType}, content)
	if err != nil {
		return "", err
	}
	resp, err := s.client.Client.SendMessageEvent(ctx, roomID, typ, payload)
	if err != nil {
		return "", err
	}
	return resp.EventID, nil
}

func callAction(e *database.Event) bool {
	return e != nil && (e.Type == rtcwire.InviteType || e.Type == rtcwire.DeclineType || e.DecryptedType == rtcwire.InviteType || e.DecryptedType == rtcwire.DeclineType)
}

// Older clients send ordinary timeline events. Keep them only for the ringing
// window, outside the homeserver's sticky map and its persistent cache.
func (s *Service) trackCallActions(roomID id.RoomID, events []*database.Event) {
	now := s.sticky.clock()
	for _, evt := range events {
		if !callAction(evt) || evt.StickyDuration.Duration > 0 || evt.RedactedBy != "" || s.isIgnoredSender(evt.Sender) {
			continue
		}
		until := evt.Timestamp.Add(callInviteSticky)
		if until.After(now.Add(callInviteSticky)) {
			until = now.Add(callInviteSticky)
		}
		if !until.After(now) {
			continue
		}
		e := stickyEventFrom(evt, until)
		e.RoomID = roomID
		e.Duration = callInviteSticky
		if e.StickyKey == "" {
			e.StickyKey = string(evt.ID)
		}
		s.rtc.actions.put(e)
	}
}
