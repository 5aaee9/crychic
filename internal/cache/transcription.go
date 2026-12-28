// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const maxPersistedTranscriptions = 2000

// GetTranscription returns a non-expired cached transcription payload and its
// expiration time. Expired rows are purged asynchronously.
func (s *Store) GetTranscription(key string, now time.Time) ([]byte, time.Time, bool) {
	if s == nil || s.db == nil || s.closed.Load() || key == "" {
		return nil, time.Time{}, false
	}
	var payload []byte
	var expiresMs, accessedMs int64
	err := s.db.QueryRowContext(
		context.Background(),
		`SELECT payload, expires_at, accessed_at FROM transcription_cache WHERE key = ?`,
		key,
	).Scan(&payload, &expiresMs, &accessedMs)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return nil, time.Time{}, false
	}
	nowMs := now.UnixMilli()
	if nowMs >= expiresMs {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM transcription_cache WHERE key = ?`, key)
		})
		return nil, time.Time{}, false
	}
	if nowMs-accessedMs > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE transcription_cache SET accessed_at = ? WHERE key = ?`, nowMs, key)
		})
	}
	return payload, time.UnixMilli(expiresMs), true
}

// PutTranscription persists one transcription payload with an expiration
// deadline and triggers coalesced expiry and capacity eviction.
func (s *Store) PutTranscription(key, roomID, eventID string, payload []byte, expires, now time.Time) {
	if s == nil || s.db == nil || s.closed.Load() || key == "" || len(payload) == 0 {
		return
	}
	_, err := s.db.ExecContext(
		context.Background(),
		`INSERT INTO transcription_cache (key, room_id, event_id, payload, expires_at, accessed_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   room_id = excluded.room_id,
		   event_id = excluded.event_id,
		   payload = excluded.payload,
		   expires_at = excluded.expires_at,
		   accessed_at = excluded.accessed_at`,
		key, roomID, eventID, payload, expires.UnixMilli(), now.UnixMilli(),
	)
	if err != nil {
		return
	}
	s.scheduleTranscriptionEviction()
}

// DeleteMessageTranscriptions removes all persisted transcriptions for one Matrix event.
func (s *Store) DeleteMessageTranscriptions(roomID, eventID string) {
	if s == nil || s.db == nil || s.closed.Load() {
		return
	}
	_, _ = s.db.ExecContext(
		context.Background(),
		`DELETE FROM transcription_cache WHERE room_id = ? AND event_id = ?`,
		roomID, eventID,
	)
}

// DeleteRoomTranscriptions removes all persisted transcriptions for one room.
func (s *Store) DeleteRoomTranscriptions(roomID string) error {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil
	}
	_, err := s.db.ExecContext(context.Background(), `DELETE FROM transcription_cache WHERE room_id = ?`, roomID)
	return err
}

// ClearTranscriptions deletes every persisted transcription entry.
func (s *Store) ClearTranscriptions() {
	if s == nil || s.db == nil || s.closed.Load() {
		return
	}
	_, _ = s.db.ExecContext(context.Background(), `DELETE FROM transcription_cache`)
}

func (s *Store) scheduleTranscriptionEviction() {
	if s.closed.Load() || !s.evictingTranscriptions.CompareAndSwap(false, true) {
		return
	}
	s.runAsync(func() {
		defer s.evictingTranscriptions.Store(false)
		s.evictTranscriptionsIfNeeded()
	})
}

func (s *Store) evictTranscriptionsIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _ = s.db.ExecContext(ctx, `DELETE FROM transcription_cache WHERE expires_at <= ?`, time.Now().UnixMilli())

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM transcription_cache`).Scan(&count); err != nil || count <= maxPersistedTranscriptions {
		return
	}
	excess := count - maxPersistedTranscriptions*8/10
	_, _ = s.db.ExecContext(
		ctx,
		`DELETE FROM transcription_cache WHERE key IN (SELECT key FROM transcription_cache ORDER BY accessed_at ASC, key ASC LIMIT ?)`,
		excess,
	)
}
