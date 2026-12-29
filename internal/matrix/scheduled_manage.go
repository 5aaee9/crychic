// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// SendScheduledNow asks the homeserver to send the scheduled message delayID
// in roomID right away.
func (s *Service) SendScheduledNow(ctx context.Context, roomID id.RoomID, delayID id.DelayID) error {
	return s.finishScheduled(ctx, roomID, delayID, event.DelayActionSend)
}

// CancelScheduled asks the homeserver not to send the scheduled message
// delayID in roomID.
func (s *Service) CancelScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) error {
	return s.finishScheduled(ctx, roomID, delayID, event.DelayActionCancel)
}

// DismissScheduled forgets the scheduled message delayID in roomID without
// asking the homeserver, for one it could not send.
func (s *Service) DismissScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) {
	s.forgetScheduled(ctx, roomID, delayID)
}

func (s *Service) finishScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID, action event.DelayAction) error {
	if s == nil || s.client == nil {
		return mxerr.ErrClientUnavailable
	}
	api := s.ServerCapabilities().DelayedEvents.API
	err := delayed.Update(ctx, s.client.Client, api, delayID, action)
	if err != nil && !errors.Is(err, delayed.ErrNotFound) && !errors.Is(err, delayed.ErrFinalised) {
		// The message may still be scheduled, so keep it.
		return err
	}
	// Done, or nothing is left on the homeserver to act on: either way the
	// record no longer describes a pending message.
	s.forgetScheduled(ctx, roomID, delayID)
	return err
}

// forgetScheduled drops the record of the scheduled message delayID.
func (s *Service) forgetScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) {
	if err := deleteScheduledDB(ctx, s.sqlDB, delayID); err != nil {
		s.log.Warn().Err(err).Str("delay_id", string(delayID)).Msg("Failed to delete scheduled message")
	}
	var removed bool
	s.store.WithTrackedLock(func(st *state.Store) { removed = st.RemoveScheduledLocked(roomID, delayID) })
	if removed {
		s.notify()
	}
}

func (s *Service) cancelLeftScheduled(msg state.ScheduledMessage) {
	if err := deleteScheduledDB(context.Background(), s.sqlDB, msg.DelayID); err != nil {
		s.log.Error().Err(err).Msg("Failed to delete scheduled message")
	}
	if msg.Failed {
		return
	}
	api := s.ServerCapabilities().DelayedEvents.API
	cli := s.client.Client
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := delayed.Update(ctx, cli, api, msg.DelayID, event.DelayActionCancel)
		if err != nil && !errors.Is(err, delayed.ErrNotFound) && !errors.Is(err, delayed.ErrFinalised) {
			s.log.Warn().Err(err).Msg("Failed to cancel delayed event after leaving")
		}
	}()
}
