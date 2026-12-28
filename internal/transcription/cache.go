// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import "time"

const (
	defaultCacheRetention   = 7 * 24 * time.Hour
	maxCachedTranscriptions = 256
)

// CacheStore persists serialized transcription results across restarts.
type CacheStore interface {
	GetTranscription(key string, now time.Time) (payload []byte, expires time.Time, ok bool)
	PutTranscription(key, roomID, eventID string, payload []byte, expires, now time.Time)
	DeleteMessageTranscriptions(roomID, eventID string)
	DeleteRoomTranscriptions(roomID string) error
	ClearTranscriptions()
}

type cachedResult struct {
	result  Result
	expires time.Time
}

type resultCache map[CacheKey]cachedResult

func (c resultCache) get(key CacheKey, now time.Time) (Result, bool) {
	if entry, ok := c[key]; ok {
		if now.Before(entry.expires) {
			return entry.result, true
		}
		delete(c, key)
	}
	return Result{}, false
}

func (c resultCache) putWithExpiry(key CacheKey, result Result, now, expires time.Time) {
	for candidate, entry := range c {
		if !now.Before(entry.expires) {
			delete(c, candidate)
		}
	}
	if _, exists := c[key]; !exists && len(c) >= maxCachedTranscriptions {
		var oldestKey CacheKey
		var oldestExpiry time.Time
		for candidate, entry := range c {
			if oldestExpiry.IsZero() || entry.expires.Before(oldestExpiry) {
				oldestKey, oldestExpiry = candidate, entry.expires
			}
		}
		delete(c, oldestKey)
	}
	c[key] = cachedResult{result: result, expires: expires}
}
