// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	membershipBackfillPage     = 100
	membershipBackfillMaxPages = 10
)

// backfillCallMemberships reads back the room's last hour of history once per
// session, when the homeserver has no sticky events. Such a homeserver does
// not redeliver memberships that fell outside a limited timeline, so without
// this a device that was offline misses a call already in progress.
// compat(msc4354)
func (s *Service) backfillCallMemberships(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || s.client == nil || s.serverSticky() || !s.rtc.startBackfill(roomID) {
		return
	}
	cutoff := s.sticky.clock().Add(-event.MaxStickyDuration)
	token := ""
	for range membershipBackfillMaxPages {
		resp, err := s.client.PaginateManual(ctx, roomID, "", token, mautrix.DirectionBackward, membershipBackfillPage)
		if err != nil {
			s.rtc.failBackfill(roomID)
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to read back call memberships")
			return
		}
		now := s.sticky.clock()
		reachedCutoff := len(resp.Events) == 0 || resp.NextBatch == ""
		for _, evt := range resp.Events {
			if evt == nil {
				continue
			}
			if evt.Timestamp.Before(cutoff) {
				reachedCutoff = true
				continue
			}
			if stickyDurationOf(evt) > 0 {
				s.sticky.put(stickyEventFrom(evt, stickyUntil(evt, now, false, false)))
			}
		}
		if reachedCutoff {
			break
		}
		token = resp.NextBatch
	}
	s.refreshRoomCall(ctx, roomID)
	s.notify()
}
