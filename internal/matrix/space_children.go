// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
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
// the space lists the room either way. The space's room list updates through
// sync.
func (s *Service) AddSpaceChild(ctx context.Context, spaceID, childID id.RoomID) error {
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
	if s.hasSpaceParent(ctx, childID, spaceID) || !s.canSendState(ctx, childID, event.StateSpaceParent) {
		return nil
	}
	// The first parent becomes the canonical one, as it is for a room
	// created in a space.
	parent := &event.SpaceParentEventContent{Via: via, Canonical: !s.hasAnySpaceParent(ctx, childID)}
	if _, err := s.client.Client.SendStateEvent(ctx, childID, event.StateSpaceParent, string(spaceID), parent); err != nil {
		s.log.Warn().Err(err).Stringer("room_id", childID).Stringer("space_id", spaceID).Msg("Failed to set the room's space parent")
	}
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
