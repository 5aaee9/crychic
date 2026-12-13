// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const maxPersistedTranslations = 5000

// GetTranslation returns a non-expired cached translation payload and its
// expiration time. Expired rows are purged asynchronously.
func (s *Store) GetTranslation(key string, now time.Time) ([]byte, time.Time, bool) {
	if s == nil || s.db == nil || s.closed.Load() || key == "" {
		return nil, time.Time{}, false
	}
	var payload []byte
	var expiresMs, accessedMs int64
	err := s.db.QueryRowContext(
		context.Background(),
		`SELECT payload, expires_at, accessed_at FROM translation_cache WHERE key = ?`,
		key,
	).Scan(&payload, &expiresMs, &accessedMs)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return nil, time.Time{}, false
	}
	nowMs := now.UnixMilli()
	if nowMs >= expiresMs {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM translation_cache WHERE key = ?`, key)
		})
		return nil, time.Time{}, false
	}
	if nowMs-accessedMs > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE translation_cache SET accessed_at = ? WHERE key = ?`, nowMs, key)
		})
	}
	return payload, time.UnixMilli(expiresMs), true
}

// PutTranslation persists one translation payload with an expiration deadline
// and triggers coalesced expiry and capacity eviction.
func (s *Store) PutTranslation(key, roomID, eventID string, payload []byte, expires, now time.Time) {
	if s == nil || s.db == nil || s.closed.Load() || key == "" || len(payload) == 0 {
		return
	}
	_, err := s.db.ExecContext(
		context.Background(),
		`INSERT INTO translation_cache (key, room_id, event_id, payload, expires_at, accessed_at)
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
	s.scheduleTranslationEviction()
}

// DeleteMessageTranslations removes all persisted translations for one Matrix event.
func (s *Store) DeleteMessageTranslations(roomID, eventID string) {
	if s == nil || s.db == nil || s.closed.Load() {
		return
	}
	_, _ = s.db.ExecContext(
		context.Background(),
		`DELETE FROM translation_cache WHERE room_id = ? AND event_id = ?`,
		roomID, eventID,
	)
}

func (s *Store) DeleteRoomTranslations(roomID string) error {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil
	}
	_, err := s.db.ExecContext(context.Background(), `DELETE FROM translation_cache WHERE room_id = ?`, roomID)
	return err
}

// ClearTranslations deletes every persisted translation entry.
func (s *Store) ClearTranslations() {
	if s == nil || s.db == nil || s.closed.Load() {
		return
	}
	_, _ = s.db.ExecContext(context.Background(), `DELETE FROM translation_cache`)
}

func (s *Store) scheduleTranslationEviction() {
	if s.closed.Load() || !s.evictingTranslations.CompareAndSwap(false, true) {
		return
	}
	s.runAsync(func() {
		defer s.evictingTranslations.Store(false)
		s.evictTranslationsIfNeeded()
	})
}

func (s *Store) evictTranslationsIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _ = s.db.ExecContext(ctx, `DELETE FROM translation_cache WHERE expires_at <= ?`, time.Now().UnixMilli())

	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM translation_cache`).Scan(&count); err != nil || count <= maxPersistedTranslations {
		return
	}
	excess := count - maxPersistedTranslations*8/10
	_, _ = s.db.ExecContext(
		ctx,
		`DELETE FROM translation_cache WHERE key IN (SELECT key FROM translation_cache ORDER BY accessed_at ASC, key ASC LIMIT ?)`,
		excess,
	)
}
