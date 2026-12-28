// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/rtcwire"

	"context"
	"errors"
	"net/http"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

var (
	ErrRoomNameRequired      = errors.New("room name is required")
	ErrRoomCreationUncertain = errors.New("room creation outcome is unknown")
	// ErrAddToSpaceFailed means the room was created but could not be
	// listed in its space.
	ErrAddToSpaceFailed = errors.New("room was created but not added to the space")
)

// CreateRoomOptions describes a group room or a space. Public controls joining
// permission. Encrypted is ignored for a space, which holds no messages.
type CreateRoomOptions struct {
	Name      string
	Topic     string
	Public    bool
	Encrypted bool
	// Space creates a space instead of a room.
	Space bool
	// Parent lists the new room in this space. A room that is not public can
	// then be joined by the space's members without an invite.
	Parent id.RoomID
}

// CreateRoom returns the created room ID. Room metadata arrives through sync.
// When the room is created but cannot be added to options.Parent, it returns
// the room ID with ErrAddToSpaceFailed.
func (s *Service) CreateRoom(ctx context.Context, options CreateRoomOptions) (id.RoomID, error) {
	if strings.TrimSpace(options.Name) == "" {
		return "", ErrRoomNameRequired
	}
	var via []string
	if options.Parent != "" {
		// Checked first so a refused link does not leave a stray room.
		if !s.CanEditSpaceChildren(ctx, options.Parent) {
			return "", ErrSpaceChildForbidden
		}
		via = s.spaceVia()
	}
	request := &mautrix.ReqCreateRoom{
		Name:       strings.TrimSpace(options.Name),
		Topic:      strings.TrimSpace(options.Topic),
		Preset:     "private_chat",
		Visibility: "private",
	}
	if options.Public {
		request.Preset = "public_chat"
	}
	if options.Space {
		request.CreationContent = map[string]any{"type": event.RoomTypeSpace}
		request.PowerLevelOverride = spacePowerLevels(options.Public)
	} else if options.Encrypted {
		request.InitialState = append(request.InitialState, stateEvent(event.StateEncryption, "",
			&event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}))
	}
	if !options.Space && !options.Public {
		request.InitialState = s.withCallSlot(request.InitialState, options.Encrypted)
	}
	if options.Parent != "" {
		request.InitialState = append(request.InitialState, stateEvent(event.StateSpaceParent, string(options.Parent),
			&event.SpaceParentEventContent{Via: via, Canonical: true}))
		if !options.Public {
			request.InitialState = append(request.InitialState, stateEvent(event.StateJoinRules, "",
				&event.JoinRulesEventContent{JoinRule: event.JoinRuleRestricted, Allow: []event.JoinRuleAllow{
					{Type: event.JoinRuleAllowRoomMembership, RoomID: options.Parent},
				}}))
		}
	}
	roomID, err := s.createRoom(ctx, request)
	if err != nil || options.Parent == "" {
		return roomID, err
	}
	if err := s.sendSpaceChild(ctx, options.Parent, roomID, via); err != nil {
		return roomID, errors.Join(ErrAddToSpaceFailed, err)
	}
	return roomID, nil
}

// withCallSlot opens the m.call slot in a private room's initial state (MSC4196).
func (s *Service) withCallSlot(initial []*event.Event, encrypted bool) []*event.Event {
	if s == nil {
		return initial
	}
	api := s.calls.RTCSupport().API
	if api == calls.RTCUnsupported {
		return initial
	}
	content := &event.RTCSlotEventContent{Status: event.RTCSlotOpen, Application: &event.RTCApplication{Type: event.RTCApplicationCall}}
	if encrypted {
		content.Encryption = &event.RTCEncryption{Type: rtcwire.Stable.PerMember}
	}
	return append(initial, stateEvent(event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}, event.RTCCallSlotID, content))
}

func stateEvent(typ event.Type, stateKey string, content any) *event.Event {
	return &event.Event{Type: typ, StateKey: &stateKey, Content: event.Content{Parsed: content}}
}

func (s *Service) createRoom(ctx context.Context, request *mautrix.ReqCreateRoom) (id.RoomID, error) {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return "", mxerr.ErrClientUnavailable
	}
	response, err := s.client.API.CreateRoom(ctx, request)
	if err != nil {
		err = classifyGuestError(err)
		var httpError mautrix.HTTPError
		if errors.As(err, &httpError) && httpError.RespError != nil && httpError.Response != nil {
			status := httpError.Response.StatusCode
			if status >= 400 && status < 500 && status != http.StatusRequestTimeout {
				return "", err
			}
		}
		return "", errors.Join(ErrRoomCreationUncertain, err)
	}
	if response == nil || response.RoomID == "" {
		return "", ErrRoomCreationUncertain
	}
	return response.RoomID, nil
}

// spacePowerLevels keeps the space's timeline to its admins, since a space
// lists rooms and holds no conversation, and lets any member of a public
// space invite others.
func spacePowerLevels(public bool) *event.PowerLevelsEventContent {
	levels := &event.PowerLevelsEventContent{EventsDefault: 100}
	if public {
		invite := 0
		levels.InvitePtr = &invite
	}
	return levels
}
