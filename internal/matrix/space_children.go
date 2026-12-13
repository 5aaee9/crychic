// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

var (
	// ErrSpaceChildForbidden means the user may not list rooms in the space.
	ErrSpaceChildForbidden = errors.New("not allowed to add rooms to this space")
	// ErrInvalidSpaceChild means the room cannot be listed in the space.
	ErrInvalidSpaceChild = errors.New("room cannot be added to this space")
)

// CanAddSpaceChild reports whether the user has joined spaceID and has the
// power level to list rooms in it.
func (s *Service) CanAddSpaceChild(ctx context.Context, spaceID id.RoomID) bool {
	if s == nil || s.store == nil || spaceID == "" {
		return false
	}
	var isSpace bool
	s.store.WithRLock(func(st *state.Store) {
		r := st.Rooms[spaceID]
		isSpace = r != nil && r.IsSpace
	})
	if !isSpace {
		return false
	}
	self := s.selfUserID()
	pl := s.roomPowerLevels(ctx, spaceID)
	return self != "" && pl != nil && pl.GetUserLevel(self) >= pl.GetEventLevel(event.StateSpaceChild)
}

// AddSpaceChild lists the joined room childID in spaceID. The space's room
// list updates through sync.
func (s *Service) AddSpaceChild(ctx context.Context, spaceID, childID id.RoomID) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	var joined bool
	s.store.WithRLock(func(st *state.Store) { joined = st.Rooms[childID] != nil })
	if childID == "" || childID == spaceID || !joined {
		return ErrInvalidSpaceChild
	}
	if !s.CanAddSpaceChild(ctx, spaceID) {
		return ErrSpaceChildForbidden
	}
	return s.sendSpaceChild(ctx, spaceID, childID, s.spaceVia())
}

func (s *Service) sendSpaceChild(ctx context.Context, spaceID, childID id.RoomID, via []string) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, spaceID, event.StateSpaceChild, string(childID), &event.SpaceChildEventContent{Via: via})
	return err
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
