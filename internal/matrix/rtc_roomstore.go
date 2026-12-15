// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/rtcwire"
)

func (s *Service) roomStateMembers(ctx context.Context, roomID id.RoomID) ([]rtcMember, error) {
	members, _, err := s.roomStateCall(ctx, roomID)
	return members, err
}

func (s *Service) roomStateCall(ctx context.Context, roomID id.RoomID) ([]rtcMember, map[id.UserID]time.Time, error) {
	events, err := s.client.DB.CurrentState.GetByType(ctx, roomID, hicli.StateCallMember)
	if err != nil {
		return nil, nil, err
	}
	type claim struct {
		rtcwire.Member
		event *database.Event
	}
	compare := func(a, b claim) int {
		return cmp.Or(
			cmp.Compare(a.CreatedMS, b.CreatedMS),
			cmp.Compare(a.event.Timestamp.UnixMilli(), b.event.Timestamp.UnixMilli()),
			cmp.Compare(a.event.ID, b.event.ID),
			cmp.Compare(a.DeviceID, b.DeviceID),
		)
	}
	now := s.sticky.clock().UnixMilli()
	latest := make(map[[2]string]claim)
	var leftAt map[id.UserID]time.Time
	for _, evt := range events {
		if evt.RedactedBy != "" || s.isIgnoredSender(evt.Sender) || evt.StateKey == nil {
			continue
		}
		members := rtcwire.ParseRoomState(string(evt.Sender), *evt.StateKey, evt.Timestamp.UnixMilli(), now, evt.Content)
		if len(members) == 0 {
			if rtcwire.IsRoomStateLeave(string(evt.Sender), *evt.StateKey, evt.Content) {
				if leftAt == nil {
					leftAt = make(map[id.UserID]time.Time)
				}
				if evt.Timestamp.Time.After(leftAt[evt.Sender]) {
					leftAt[evt.Sender] = evt.Timestamp.Time
				}
			}
			continue
		}
		if !s.isJoinedMember(ctx, roomID, evt.Sender) {
			continue
		}
		// A device can appear in both a user-wide array and its own state event.
		for _, m := range members {
			key := [2]string{m.Sender, m.DeviceID}
			next := claim{m, evt}
			if old, ok := latest[key]; !ok || compare(next, old) > 0 {
				latest[key] = next
			}
		}
	}
	claims := slices.SortedFunc(maps.Values(latest), compare)
	var out []rtcMember
	for _, c := range claims {
		created, expires := time.UnixMilli(c.CreatedMS), time.UnixMilli(c.ExpiresMS)
		content := rtcwire.Membership{
			Member:      rtcwire.IdentityClaim{ID: c.MemberID, Membership: rtcwire.Joined, UserID: c.event.Sender, DeviceID: id.DeviceID(c.DeviceID)},
			Application: &rtcwire.Application{Type: rtcwire.ApplicationCall, CallIntent: c.Intent},
		}
		focus := c.ActiveFocus(claims[0].Member)
		if focus.ServiceURL != "" || focus.URL != "" {
			content.Transports = &rtcwire.Transports{Published: []rtcwire.PublishedTransport{{Type: focus.Type, URL: focus.URL, LegacyURL: focus.ServiceURL, ServerName: focus.ServerName}}}
		}
		out = append(out, rtcMember{
			Event: StickyEvent{
				RoomID: roomID, EventID: c.event.ID, Sender: c.event.Sender, Type: c.event.Type,
				Content: c.event.Content, Timestamp: created, Duration: expires.Sub(created), ExpiresAt: expires,
			},
			Content:           content,
			RoomStateMultiSFU: c.MultiSFU,
		})
	}
	return out, leftAt, nil
}
