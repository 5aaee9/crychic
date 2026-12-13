// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/tidwall/gjson"
	"go.mau.fi/gomuks/pkg/hicli/database"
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
		return ErrClientUnavailable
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
	content := event.JoinRulesEventContent{JoinRule: event.JoinRuleInvite}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
	if err != nil {
		return err
	}
	if evt != nil && len(evt.Content) > 0 {
		if err := json.Unmarshal(evt.Content, &content); err != nil {
			return err
		}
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
		if slices.ContainsFunc(content.Allow, func(allow event.JoinRuleAllow) bool {
			return allow.Type == event.JoinRuleAllowRoomMembership && allow.RoomID == spaceID
		}) {
			return nil
		}
	default:
		return nil
	}
	content.Allow = append(content.Allow, event.JoinRuleAllow{Type: event.JoinRuleAllowRoomMembership, RoomID: spaceID})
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

func (s *Service) sendSpaceChild(ctx context.Context, spaceID, childID id.RoomID, via []string) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, spaceID, event.StateSpaceChild, string(childID), &event.SpaceChildEventContent{Via: via})
	return err
}

// RemoveSpaceChild unlists childID from spaceID. Where the user may, it also
// drops the room's own link to the space. Failing that is only logged: the
// space no longer lists the room either way.
func (s *Service) RemoveSpaceChild(ctx context.Context, spaceID, childID id.RoomID) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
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
	if !s.hasSpaceParent(ctx, childID, spaceID) || !s.canSendState(ctx, childID, event.StateSpaceParent) {
		return nil
	}
	if _, err := s.client.Client.SendStateEvent(ctx, childID, event.StateSpaceParent, string(spaceID), struct{}{}); err != nil {
		s.log.Warn().Err(err).Stringer("room_id", childID).Stringer("space_id", spaceID).Msg("Failed to remove the room's space parent")
	}
	return nil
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
