// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"strconv"
	"testing"
	"time"
)

func TestResultCacheExpiresAndEvictsOldest(t *testing.T) {
	cache := make(resultCache)
	started := time.Unix(1, 0)
	interval := time.Nanosecond
	for index := range maxCachedTranslations + 1 {
		cache.put(CacheKey{EventID: strconv.Itoa(index)}, Result{}, started.Add(time.Duration(index)*interval))
	}
	if _, found := cache.get(CacheKey{EventID: "0"}, started.Add(cacheRetention-interval)); found {
		t.Fatal("oldest entry survived capacity eviction")
	}
	lastKey := CacheKey{EventID: strconv.Itoa(maxCachedTranslations)}
	expires := started.Add(maxCachedTranslations * interval).Add(cacheRetention)
	if _, found := cache.get(lastKey, expires.Add(-interval)); !found {
		t.Fatal("newest entry disappeared before expiration")
	}
	if _, found := cache.get(lastKey, expires); found {
		t.Fatal("expired result was returned")
	}
}
