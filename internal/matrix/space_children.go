// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

var (
	// ErrSpaceChildForbidden means the user may not change the space's rooms.
	ErrSpaceChildForbidden = errors.New("not allowed to change the rooms of this space")
	// ErrInvalidSpaceChild means the room cannot be listed in the space.
	ErrInvalidSpaceChild = errors.New("room cannot be added to this space")
	// ErrSpaceMembersNotAdmitted means the room was listed in the space, but
	// its members still need an invite to join it.
	ErrSpaceMembersNotAdmitted = errors.New("room was added but space members cannot join it")
	// ErrSpaceMembersStillAdmitted means the room was removed from the space,
	// but the space's members can still join it without an invite.
	ErrSpaceMembersStillAdmitted = errors.New("room was removed but space members can still join it")
	// errJoinRuleForbidden means the user may not change who can join the room.
	errJoinRuleForbidden = errors.New("not allowed to change who can join this room")
	// errNoRestrictedJoins means the room's version cannot admit members of
	// another room.
	errNoRestrictedJoins = errors.New("room version does not support joining through a space")
)

// CanEditSpaceChildren reports whether the user has joined spaceID and has the
// power level to add rooms to it or remove them.
func (s *Service) CanEditSpaceChildren(ctx context.Context, spaceID id.RoomID) bool {
	if s == nil || s.store == nil || spaceID == "" {
		return false
	}
	var isSpace bool
	s.store.WithRLock(func(st *state.Store) {
		r := st.Rooms[spaceID]
		isSpace = r != nil && r.IsSpace
	})
	return isSpace && s.canSendState(ctx, spaceID, event.StateSpaceChild)
}

func (s *Service) canSendState(ctx context.Context, roomID id.RoomID, typ event.Type) bool {
	self := s.selfUserID()
	pl := s.roomPowerLevels(ctx, roomID)
	return self != "" && pl != nil && pl.GetUserLevel(self) >= pl.GetEventLevel(typ)
}

// AddSpaceChild lists the joined room childID in spaceID and, where the user
// may, names spaceID as the room's parent. Failing the latter is only logged:
// the space lists the room either way. With admitMembers, members of the
// space may then join the room without an invite; failing that returns
// ErrSpaceMembersNotAdmitted. The space's room list updates through sync.
func (s *Service) AddSpaceChild(ctx context.Context, spaceID, childID id.RoomID, admitMembers bool) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	var joined bool
	s.store.WithRLock(func(st *state.Store) { joined = st.Rooms[childID] != nil })
	if childID == "" || childID == spaceID || !joined {
		return ErrInvalidSpaceChild
	}
	if !s.CanEditSpaceChildren(ctx, spaceID) {
		return ErrSpaceChildForbidden
	}
	via := s.spaceVia()
	if err := s.sendSpaceChild(ctx, spaceID, childID, via); err != nil {
		return err
	}
	s.linkSpaceParent(ctx, spaceID, childID, via)
	if !admitMembers {
		return nil
	}
	if err := s.admitSpaceMembers(ctx, childID, spaceID); err != nil {
		return errors.Join(ErrSpaceMembersNotAdmitted, err)
	}
	return nil
}

// linkSpaceParent names spaceID as a parent of roomID where the user may.
func (s *Service) linkSpaceParent(ctx context.Context, spaceID, roomID id.RoomID, via []string) {
	if s.hasSpaceParent(ctx, roomID, spaceID) || !s.canSendState(ctx, roomID, event.StateSpaceParent) {
		return
	}
	// The first parent becomes the canonical one, as it is for a room
	// created in a space.
	parent := &event.SpaceParentEventContent{Via: via, Canonical: !s.hasAnySpaceParent(ctx, roomID)}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateSpaceParent, string(spaceID), parent); err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Stringer("space_id", spaceID).Msg("Failed to set the room's space parent")
	}
}

// admitSpaceMembers lets members of spaceID join roomID without an invite. An
// invite-only or knock room becomes restricted or knock_restricted to the
// space, and a restricted room adds the space to the rooms it admits. A room
// anyone can join is left as it is.
func (s *Service) admitSpaceMembers(ctx context.Context, roomID, spaceID id.RoomID) error {
	if !s.canSendState(ctx, roomID, event.StateJoinRules) {
		return errJoinRuleForbidden
	}
	content, err := s.currentJoinRules(ctx, roomID)
	if err != nil {
		return err
	}
	version := id.RoomVersion("1")
	if createEvt := s.roomCreateEvent(ctx, roomID); createEvt != nil && createEvt.Content.AsCreate().RoomVersion != "" {
		version = createEvt.Content.AsCreate().RoomVersion
	}
	switch content.JoinRule {
	case event.JoinRuleInvite:
		if !version.RestrictedJoins() {
			return errNoRestrictedJoins
		}
		content.JoinRule, content.Allow = event.JoinRuleRestricted, nil
	case event.JoinRuleKnock:
		if !version.KnockRestricted() {
			return errNoRestrictedJoins
		}
		content.JoinRule, content.Allow = event.JoinRuleKnockRestricted, nil
	case event.JoinRuleRestricted, event.JoinRuleKnockRestricted:
		if admitsSpace(content, spaceID) {
			return nil
		}
	default:
		return nil
	}
	content.Allow = append(content.Allow, event.JoinRuleAllow{Type: event.JoinRuleAllowRoomMembership, RoomID: spaceID})
	return s.sendJoinRules(ctx, roomID, content)
}

func (s *Service) sendSpaceChild(ctx context.Context, spaceID, childID id.RoomID, via []string) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, spaceID, event.StateSpaceChild, string(childID), &event.SpaceChildEventContent{Via: via})
	return err
}

// RemoveSpaceChild unlists childID from spaceID. Where the user may, it also
// drops the room's own link to the space. Failing that is only logged: the
// space no longer lists the room either way. With revokeMembers, members of
// the space then need an invite again; failing that returns
// ErrSpaceMembersStillAdmitted.
func (s *Service) RemoveSpaceChild(ctx context.Context, spaceID, childID id.RoomID, revokeMembers bool) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if childID == "" || childID == spaceID {
		return ErrInvalidSpaceChild
	}
	if !s.CanEditSpaceChildren(ctx, spaceID) {
		return ErrSpaceChildForbidden
	}
	if _, err := s.client.Client.SendStateEvent(ctx, spaceID, event.StateSpaceChild, string(childID), struct{}{}); err != nil {
		return err
	}
	if s.hasSpaceParent(ctx, childID, spaceID) && s.canSendState(ctx, childID, event.StateSpaceParent) {
		if _, err := s.client.Client.SendStateEvent(ctx, childID, event.StateSpaceParent, string(spaceID), struct{}{}); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", childID).Stringer("space_id", spaceID).Msg("Failed to remove the room's space parent")
		}
	}
	if !revokeMembers {
		return nil
	}
	if err := s.revokeSpaceMembers(ctx, childID, spaceID); err != nil {
		return errors.Join(ErrSpaceMembersStillAdmitted, err)
	}
	return nil
}

// CanRevokeSpaceMembers reports whether roomID lets members of spaceID join
// without an invite and the user may change that.
func (s *Service) CanRevokeSpaceMembers(ctx context.Context, roomID, spaceID id.RoomID) bool {
	if s == nil || s.client == nil || s.client.DB == nil || !s.canSendState(ctx, roomID, event.StateJoinRules) {
		return false
	}
	content, err := s.currentJoinRules(ctx, roomID)
	return err == nil && admitsSpace(content, spaceID)
}

// revokeSpaceMembers stops members of spaceID joining roomID without an
// invite. A room that admits no other room's members falls back to invite
// only, or to knocking if it allowed that.
func (s *Service) revokeSpaceMembers(ctx context.Context, roomID, spaceID id.RoomID) error {
	if !s.canSendState(ctx, roomID, event.StateJoinRules) {
		return errJoinRuleForbidden
	}
	content, err := s.currentJoinRules(ctx, roomID)
	if err != nil || !admitsSpace(content, spaceID) {
		return err
	}
	content.Allow = slices.DeleteFunc(content.Allow, func(allow event.JoinRuleAllow) bool {
		return allow.Type == event.JoinRuleAllowRoomMembership && allow.RoomID == spaceID
	})
	if len(content.Allow) == 0 {
		content.Allow = nil
		if content.JoinRule == event.JoinRuleKnockRestricted {
			content.JoinRule = event.JoinRuleKnock
		} else {
			content.JoinRule = event.JoinRuleInvite
		}
	}
	return s.sendJoinRules(ctx, roomID, content)
}

// admitsSpace reports whether join rules let members of spaceID join.
func admitsSpace(content event.JoinRulesEventContent, spaceID id.RoomID) bool {
	if content.JoinRule != event.JoinRuleRestricted && content.JoinRule != event.JoinRuleKnockRestricted {
		return false
	}
	return slices.ContainsFunc(content.Allow, func(allow event.JoinRuleAllow) bool {
		return allow.Type == event.JoinRuleAllowRoomMembership && allow.RoomID == spaceID
	})
}

// currentJoinRules reads roomID's join rules. A room without them is invite only.
func (s *Service) currentJoinRules(ctx context.Context, roomID id.RoomID) (event.JoinRulesEventContent, error) {
	content := event.JoinRulesEventContent{JoinRule: event.JoinRuleInvite}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		return content, err
	}
	err = json.Unmarshal(evt.Content, &content)
	return content, err
}

// sendJoinRules sets roomID's join rules and caches the new rule.
func (s *Service) sendJoinRules(ctx context.Context, roomID id.RoomID, content event.JoinRulesEventContent) error {
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateJoinRules, "", &content); err != nil {
		return err
	}
	s.mu.Lock()
	if s.joinRules == nil {
		s.joinRules = make(map[id.RoomID]event.JoinRule)
	}
	s.joinRules[roomID] = content.JoinRule
	s.mu.Unlock()
	s.notify()
	return nil
}

// MoveSpaceChild moves childID by delta places among the children of spaceID
// the room sidebar lists with it (see state.Store.SpaceChildSiblings),
// writing the fewest child orders that achieve it. The sidebar updates at
// once; a failed write puts back every order the server did not accept.
func (s *Service) MoveSpaceChild(ctx context.Context, spaceID, childID id.RoomID, delta int) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if !s.CanEditSpaceChildren(ctx, spaceID) {
		return ErrSpaceChildForbidden
	}
	s.spaceOrderMu.Lock()
	defer s.spaceOrderMu.Unlock()

	items, from := s.store.SpaceChildSiblings(spaceID, childID)
	to := from + delta
	if from < 0 || to < 0 || to >= len(items) {
		return ErrInvalidSpaceChild
	}
	updates := state.PlanSpaceOrderMove(items, from, to)
	if len(updates) == 0 {
		return nil
	}
	prev := make(map[id.RoomID]string, len(updates))
	s.store.WithLock(func(st *state.Store) {
		orders := st.SpaceChildOrders[spaceID]
		if orders == nil {
			orders = make(map[id.RoomID]string)
			st.SpaceChildOrders[spaceID] = orders
		}
		for _, u := range updates {
			prev[u.RoomID] = orders[u.RoomID]
			orders[u.RoomID] = u.Order
		}
	})
	s.notify()

	for i, u := range updates {
		if err := s.setSpaceChildOrder(ctx, spaceID, u.RoomID, u.Order); err != nil {
			s.undoSpaceChildOrders(spaceID, updates[i:], prev)
			return fmt.Errorf("set order of %s: %w", u.RoomID, err)
		}
	}
	return nil
}

// setSpaceChildOrder sets the order of childID in spaceID, keeping every other
// field of the child event.
func (s *Service) setSpaceChildOrder(ctx context.Context, spaceID, childID id.RoomID, order string) error {
	evt, err := s.client.DB.CurrentState.Get(ctx, spaceID, event.StateSpaceChild, string(childID))
	if err != nil {
		return err
	}
	if evt == nil || !gjson.GetBytes(evt.Content, "via").IsArray() {
		return ErrInvalidSpaceChild
	}
	_, err = s.client.Client.SendStateEvent(ctx, spaceID, event.StateSpaceChild, string(childID), buildSpaceOrder(evt.Content, order))
	return err
}

// undoSpaceChildOrders restores the child orders the server did not accept,
// unless a sync has replaced them since.
func (s *Service) undoSpaceChildOrders(spaceID id.RoomID, undo []state.SpaceOrderUpdate, prev map[id.RoomID]string) {
	s.store.WithLock(func(st *state.Store) {
		orders := st.SpaceChildOrders[spaceID]
		for _, u := range undo {
			if orders[u.RoomID] != u.Order {
				continue
			}
			if p := prev[u.RoomID]; p != "" {
				orders[u.RoomID] = p
			} else {
				delete(orders, u.RoomID)
			}
		}
	})
	s.notify()
}

// hasSpaceParent reports whether the joined room roomID names spaceID as a parent.
func (s *Service) hasSpaceParent(ctx context.Context, roomID, spaceID id.RoomID) bool {
	if s.client.DB == nil {
		return false
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateSpaceParent, string(spaceID))
	return err == nil && evt != nil && gjson.GetBytes(evt.Content, "via").IsArray()
}

// hasAnySpaceParent reports whether the joined room roomID names any parent space.
func (s *Service) hasAnySpaceParent(ctx context.Context, roomID id.RoomID) bool {
	if s.client.DB == nil {
		return false
	}
	evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(evts, func(evt *database.Event) bool {
		return evt.Type == event.StateSpaceParent.Type && gjson.GetBytes(evt.Content, "via").IsArray()
	})
}

// spaceVia names the user's own homeserver, which is in every room the user
// links, so others can join through it. Room IDs from version 12 on carry no
// server name to use instead.
func (s *Service) spaceVia() []string {
	if server := s.selfUserID().Homeserver(); server != "" {
		return []string{server}
	}
	return nil
}
