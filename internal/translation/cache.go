// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import "time"

const (
	cacheRetention        = 7 * 24 * time.Hour
	maxCachedTranslations = 512
)

// CacheStore persists serialized translation results across restarts.
type CacheStore interface {
	GetTranslation(key string, now time.Time) (payload []byte, expires time.Time, ok bool)
	PutTranslation(key, roomID, eventID string, payload []byte, expires, now time.Time)
	DeleteMessageTranslations(roomID, eventID string)
	ClearTranslations()
}

type cachedResult struct {
	result  Result
	expires time.Time
}

// resultCache is guarded by Manager.mutex. Results are immutable while cached.
type resultCache map[CacheKey]cachedResult

func (cache resultCache) get(key CacheKey, now time.Time) (Result, bool) {
	if entry, found := cache[key]; found {
		if now.Before(entry.expires) {
			return entry.result, true
		}
		delete(cache, key)
	}
	return Result{}, false
}

func (cache resultCache) put(key CacheKey, result Result, now time.Time) {
	cache.putWithExpiry(key, result, now, now.Add(cacheRetention))
}

func (cache resultCache) putWithExpiry(key CacheKey, result Result, now, expires time.Time) {
	for candidate, entry := range cache {
		if !now.Before(entry.expires) {
			delete(cache, candidate)
		}
	}
	if _, exists := cache[key]; !exists && len(cache) >= maxCachedTranslations {
		var oldestKey CacheKey
		var oldestExpiry time.Time
		for candidate, entry := range cache {
			if oldestExpiry.IsZero() || entry.expires.Before(oldestExpiry) {
				oldestKey, oldestExpiry = candidate, entry.expires
			}
		}
		delete(cache, oldestKey)
	}
	cache[key] = cachedResult{result: result, expires: expires}
}
