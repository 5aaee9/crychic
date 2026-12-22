// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/state"
)

// KnockRequest is a user asking to join a room whose join rule allows
// knocking.
type KnockRequest struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	Reason      string
	RequestedAt time.Time
}

// JoinRuleAllowsKnock reports whether users outside a room with rule may ask
// to join it.
func JoinRuleAllowsKnock(rule event.JoinRule) bool {
	return rule == event.JoinRuleKnock || rule == event.JoinRuleKnockRestricted
}

// KnockRoom asks to join a room by ID or #alias:server, through the via
// servers when given. The room's moderators can accept the request, which
// invites the user, or deny it.
func (s *Service) KnockRoom(ctx context.Context, roomIDOrAlias string, via []string, reason string) (id.RoomID, error) {
	if s.client == nil || s.client.Client == nil {
		return "", mxerr.ErrClientUnavailable
	}
	target := strings.TrimSpace(roomIDOrAlias)
	if target == "" {
		return "", mxerr.ErrClientUnavailable
	}
	resp, err := s.client.Client.KnockRoom(ctx, target, &mautrix.ReqKnockRoom{
		Via:    via,
		Reason: strings.TrimSpace(reason),
	})
	if err != nil {
		return "", err
	}
	return resp.RoomID, nil
}

// WithdrawKnock retracts the user's own pending request to join roomID.
func (s *Service) WithdrawKnock(ctx context.Context, roomID id.RoomID) error {
	return s.LeaveRoom(ctx, roomID)
}

// AcceptKnock lets userID in by inviting them, as the spec answers a knock.
func (s *Service) AcceptKnock(ctx context.Context, roomID id.RoomID, userID id.UserID) (InviteHistoryNotice, error) {
	return s.InviteUser(ctx, roomID, userID)
}

// DenyKnock refuses userID's request to join by setting their membership to
// leave. They can ask again later.
func (s *Service) DenyKnock(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	return s.KickUser(ctx, roomID, userID, "")
}

// GetKnockRequests returns the pending requests to join roomID from local
// state, oldest first.
func (s *Service) GetKnockRequests(ctx context.Context, roomID id.RoomID) []KnockRequest {
	if s.client == nil || s.client.DB == nil || roomID == "" {
		return nil
	}
	evts, err := s.client.DB.CurrentState.GetMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	return knockRequestsFromMembers(evts)
}

// KnockRequestCount counts the pending requests to join roomID among the
// members loaded in memory, without reading the database.
func (s *Service) KnockRequestCount(roomID id.RoomID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, meta := range s.memberNames[roomID] {
		if meta.Membership == string(event.MembershipKnock) {
			n++
		}
	}
	return n
}

func knockRequestsFromMembers(evts []*database.Event) []KnockRequest {
	var out []KnockRequest
	for _, evt := range evts {
		if evt == nil || evt.StateKey == nil || *evt.StateKey == "" || len(evt.Content) == 0 {
			continue
		}
		var mc event.MemberEventContent
		if err := json.Unmarshal(evt.Content, &mc); err != nil || mc.Membership != event.MembershipKnock {
			continue
		}
		uid := id.UserID(*evt.StateKey)
		name := strings.TrimSpace(mc.Displayname)
		if name == "" {
			name = string(uid)
		}
		out = append(out, KnockRequest{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   mc.AvatarURL,
			ColorIndex:  state.ColorIndexFor(string(uid)),
			Reason:      strings.TrimSpace(mc.Reason),
			RequestedAt: evt.Timestamp.Time,
		})
	}
	slices.SortFunc(out, func(a, b KnockRequest) int {
		if c := a.RequestedAt.Compare(b.RequestedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.UserID, b.UserID)
	})
	return out
}
