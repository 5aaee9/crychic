// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// RoomModerationCaps describes the current user's moderation permissions in a room.
type RoomModerationCaps struct {
	OwnPowerLevel         int
	OwnIsCreator          bool
	SendThreshold         int
	InviteLevel           int
	KickLevel             int
	BanLevel              int
	PowerLevelsEventLevel int
	CanInvite             bool
	CanKick               bool
	CanBan                bool
	CanChangePowerLevels  bool
	CanNotifyRoom         bool
}

// CanKickUser reports whether the current user can kick a member at targetLevel.
func (c RoomModerationCaps) CanKickUser(targetLevel int) bool {
	return c.CanKick && c.OwnPowerLevel > targetLevel
}

// CanBanUser reports whether the current user can ban a member at targetLevel.
func (c RoomModerationCaps) CanBanUser(targetLevel int) bool {
	return c.CanBan && c.OwnPowerLevel > targetLevel
}

// CanChangeUserLevel reports whether the current user can change a member's power level.
func (c RoomModerationCaps) CanChangeUserLevel(targetLevel int) bool {
	return c.CanChangePowerLevels && c.OwnPowerLevel > targetLevel
}

// BannedMember describes a user currently banned from a room.
type BannedMember struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	Reason      string
}

func (s *Service) roomCreateEvent(ctx context.Context, roomID id.RoomID) *event.Event {
	if roomID == "" {
		return nil
	}
	s.mu.Lock()
	cached := s.createEvents[roomID]
	s.mu.Unlock()
	if cached != nil {
		return cached
	}
	if s.client == nil || s.client.DB == nil {
		return nil
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateCreate, "")
	if err != nil || evt == nil {
		return nil
	}
	createEvt := parseCreateEvent(roomID, evt)
	if createEvt == nil {
		return nil
	}
	s.mu.Lock()
	if s.createEvents == nil {
		s.createEvents = make(map[id.RoomID]*event.Event)
	}
	s.createEvents[roomID] = createEvt
	s.mu.Unlock()
	return createEvt
}

func (s *Service) roomPowerLevels(ctx context.Context, roomID id.RoomID) *event.PowerLevelsEventContent {
	if roomID == "" {
		return nil
	}
	s.mu.Lock()
	cached := s.powerLevels[roomID]
	s.mu.Unlock()
	if cached != nil {
		if cached.CreateEvent == nil {
			if createEvt := s.roomCreateEvent(ctx, roomID); createEvt != nil {
				s.mu.Lock()
				cached.CreateEvent = createEvt
				s.mu.Unlock()
			}
		}
		return cached
	}
	createEvt := s.roomCreateEvent(ctx, roomID)
	if s.client == nil || s.client.DB == nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StatePowerLevels, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	var pl event.PowerLevelsEventContent
	if err := json.Unmarshal(evt.Content, &pl); err != nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	pl.CreateEvent = createEvt
	s.mu.Lock()
	if s.powerLevels == nil {
		s.powerLevels = make(map[id.RoomID]*event.PowerLevelsEventContent)
	}
	s.powerLevels[roomID] = &pl
	s.mu.Unlock()
	return &pl
}

// GetRoomModerationCaps returns the current user's moderation capabilities in roomID.
func (s *Service) GetRoomModerationCaps(ctx context.Context, roomID id.RoomID) RoomModerationCaps {
	if roomID == "" {
		return RoomModerationCaps{}
	}
	selfID := s.selfUserID()
	if selfID == "" {
		return RoomModerationCaps{}
	}
	pl := s.roomPowerLevels(ctx, roomID)
	if pl == nil {
		// No power levels event cached yet: default Matrix spec values.
		return RoomModerationCaps{
			InviteLevel:           0,
			KickLevel:             50,
			BanLevel:              50,
			PowerLevelsEventLevel: 50,
		}
	}
	own := pl.GetUserLevel(selfID)
	ownIsCreator := isRoomCreator(pl, selfID)
	inviteLvl := pl.Invite()
	kickLvl := pl.Kick()
	banLvl := pl.Ban()
	plLvl := pl.GetEventLevel(event.StatePowerLevels)
	return RoomModerationCaps{
		OwnPowerLevel:         own,
		OwnIsCreator:          ownIsCreator,
		SendThreshold:         sendMessagePowerLevel(pl, s.isRoomEncrypted(ctx, roomID)),
		InviteLevel:           inviteLvl,
		KickLevel:             kickLvl,
		BanLevel:              banLvl,
		PowerLevelsEventLevel: plLvl,
		CanInvite:             ownIsCreator || own >= inviteLvl,
		CanKick:               ownIsCreator || own >= kickLvl,
		CanBan:                ownIsCreator || own >= banLvl,
		CanChangePowerLevels:  ownIsCreator || own >= plLvl,
		CanNotifyRoom:         ownIsCreator || own >= pl.Notifications.Room(),
	}
}

// GetMemberPowerLevel returns userID's power level in roomID.
func (s *Service) GetMemberPowerLevel(ctx context.Context, roomID id.RoomID, userID id.UserID) int {
	if roomID == "" || userID == "" {
		return 0
	}
	pl := s.roomPowerLevels(ctx, roomID)
	if pl == nil {
		return 0
	}
	return pl.GetUserLevel(userID)
}

type InviteHistoryNotice = jsoncmd.InviteHistoryNotice

const (
	HistoryNoEligibleDevices = jsoncmd.HistoryNoEligibleDevices
	HistoryShareFailed       = jsoncmd.HistoryShareFailed
)

// InviteUser invites userID into roomID.
func (s *Service) InviteUser(ctx context.Context, roomID id.RoomID, userID id.UserID) (InviteHistoryNotice, error) {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	uid := id.UserID(strings.TrimSpace(string(userID)))
	if !strings.HasPrefix(string(uid), "@") || !strings.Contains(string(uid), ":") {
		return "", fmt.Errorf("enter a full Matrix ID (e.g. @user:example.org)")
	}
	return s.setMembership(ctx, jsoncmd.SetMembershipParams{Action: "invite", RoomID: roomID, UserID: uid})
}

func (s *Service) setMembership(ctx context.Context, params jsoncmd.SetMembershipParams) (InviteHistoryNotice, error) {
	if s.client == nil || s.client.API == nil || s.client.Client == nil || params.RoomID == "" || params.UserID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	params.Reason = strings.TrimSpace(params.Reason)
	notice, err := s.client.API.SetMembership(ctx, &params)
	if params.Action == "invite" {
		err = classifyInviteError(err)
	}
	return notice, err
}

// KickUser removes userID from roomID with an optional reason.
func (s *Service) KickUser(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string) error {
	_, err := s.setMembership(ctx, jsoncmd.SetMembershipParams{Action: "kick", RoomID: roomID, UserID: userID, Reason: reason})
	return err
}

// BanUser bans userID from roomID with an optional reason.
func (s *Service) BanUser(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string) error {
	return s.BanUserWithOptions(ctx, roomID, userID, reason, false)
}

// BanUserWithOptions can suggest hiding the user's messages (MSC4293).
// This flag does not issue redactions or guarantee that clients hide them.
func (s *Service) BanUserWithOptions(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error {
	_, err := s.setMembership(ctx, jsoncmd.SetMembershipParams{
		Action: "ban", RoomID: roomID, UserID: userID, Reason: reason,
		MSC4293RedactEvents: redactEvents,
	})
	return err
}

// UnbanUser unbans userID from roomID.
func (s *Service) UnbanUser(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	_, err := s.setMembership(ctx, jsoncmd.SetMembershipParams{Action: "unban", RoomID: roomID, UserID: userID})
	return err
}

// GetBannedMembers returns all users currently banned in roomID from local state.
func (s *Service) GetBannedMembers(ctx context.Context, roomID id.RoomID) []BannedMember {
	if s.client == nil || s.client.DB == nil || roomID == "" {
		return nil
	}
	evts, err := s.client.DB.CurrentState.GetMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	var out []BannedMember
	for _, evt := range evts {
		if evt == nil || evt.StateKey == nil || *evt.StateKey == "" || len(evt.Content) == 0 {
			continue
		}
		var mc event.MemberEventContent
		if err := json.Unmarshal(evt.Content, &mc); err != nil {
			continue
		}
		if mc.Membership != event.MembershipBan {
			continue
		}
		uid := id.UserID(*evt.StateKey)
		name := mc.Displayname
		if name == "" {
			name = string(uid)
		}
		out = append(out, BannedMember{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   mc.AvatarURL,
			ColorIndex:  state.ColorIndexFor(string(uid)),
			Reason:      mc.Reason,
		})
	}
	slices.SortFunc(out, func(a, b BannedMember) int {
		return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
	return out
}
