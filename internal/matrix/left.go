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

var ErrRoomNotLeft = errors.New("room has not been left")

func (s *Service) LeaveAndForgetRoom(ctx context.Context, rid id.RoomID) error {
	if err := s.LeaveRoom(ctx, rid); err != nil {
		return err
	}
	if s.ServerCapabilities().ForgetForcedUponLeave {
		return nil
	}
	return s.client.ForgetRoom(ctx, rid)
}

func (s *Service) ForgetRoom(ctx context.Context, rid id.RoomID) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if !s.store.IsLeftRoom(rid) {
		return ErrRoomNotLeft
	}
	if s.ServerCapabilities().ForgetForcedUponLeave {
		return s.client.PurgeLeftRoom(ctx, rid)
	}
	return s.client.ForgetRoom(ctx, rid)
}

func (s *Service) purgeArchivedRooms(ctx context.Context) {
	rooms, err := s.client.DB.Room.GetArchivedSince(ctx, 0)
	if err != nil {
		s.log.Error().Err(err).Msg("Failed to load left rooms")
		return
	}
	for _, r := range rooms {
		if err = s.client.PurgeLeftRoom(ctx, r.ID); err != nil {
			s.log.Error().Err(err).Stringer("room_id", r.ID).Msg("Failed to purge left room")
		}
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

func (s *Service) forgetRoomData(rid id.RoomID) {
	s.mu.Lock()
	s.eventCache.removeRoom(rid)
	for key := range s.sentReceipts {
		if key.room == rid {
			delete(s.sentReceipts, key)
		}
	}
	s.mu.Unlock()
	s.readSaveMu.Lock()
	delete(s.pendingReadPos, rid)
	s.readSaveMu.Unlock()
	if s.cache != nil {
		if err := s.cache.DeleteRoomTranslations(string(rid)); err != nil {
			s.log.Error().Err(err).Msg("Failed to delete room translations")
		}
	}
	if s.sqlDB == nil {
		return
	}
	ctx := context.Background()
	if _, err := s.sqlDB.ExecContext(ctx, "DELETE FROM crychic_read_positions WHERE room_id=?", rid); err != nil {
		s.log.Error().Err(err).Msg("Failed to delete room read position")
	}
	rows, err := s.sqlDB.QueryContext(ctx, "DELETE FROM crychic_revealed_media WHERE room_id=? RETURNING event_id", rid)
	if err != nil {
		s.log.Error().Err(err).Msg("Failed to delete revealed media")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var eid id.EventID
		if err = rows.Scan(&eid); err != nil {
			s.log.Error().Err(err).Msg("Failed to read deleted media")
			return
		}
		s.mu.Lock()
		delete(s.revealedMedia, eid)
		s.mu.Unlock()
	}
	if err = rows.Err(); err != nil {
		s.log.Error().Err(err).Msg("Failed to delete revealed media")
	}
}
