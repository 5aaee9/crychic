// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestManagerCachePolicyAndExplicitRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
			calls++
			return testResult(request, "hello"), nil
		}}
		manager := selectedManager(t, provider)
		manager.SetCache(true, time.Second)
		request := helloRequest()
		for range 2 {
			if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
				t.Fatal(err)
			}
		}
		if calls != 1 {
			t.Fatalf("cached calls = %d", calls)
		}
		time.Sleep(time.Second)
		if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
			t.Fatal(err)
		}
		if calls != 2 {
			t.Fatal("custom retention was ignored")
		}
		manager.Invalidate(testMessage)
		if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
			t.Fatal(err)
		}
		if calls != 3 {
			t.Fatal("refresh reused cached result")
		}
		manager.SetCache(false, 0)
		for range 2 {
			if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
				t.Fatal(err)
			}
		}
		if calls != 5 {
			t.Fatal("disabled cache reused result")
		}
		manager.Close()
		_, err := manager.Translate(t.Context(), testMessage, request)
		requireErrorKind(t, err, ErrorUnavailable)
	})
}

func TestManagerCustomDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &testProvider{id: "model", translate: func(ctx context.Context, _ Request) (Result, error) { <-ctx.Done(); return Result{}, ctx.Err() }}
		manager := selectedManager(t, provider)
		manager.SetTimeout(2 * defaultTranslationTimeout)
		started := time.Now()
		_, err := manager.Translate(t.Context(), testMessage, helloRequest())
		if err != context.DeadlineExceeded || time.Since(started) != 2*defaultTranslationTimeout {
			t.Fatalf("deadline = %v after %v", err, time.Since(started))
		}
	})
}

type memoryTranslationCache struct {
	entries map[string]struct {
		roomID, eventID string
		payload         []byte
		expires         time.Time
	}
}

func (m *memoryTranslationCache) GetTranslation(key string, now time.Time) ([]byte, time.Time, bool) {
	e, ok := m.entries[key]
	if !ok || !now.Before(e.expires) {
		return nil, time.Time{}, false
	}
	return e.payload, e.expires, true
}

func (m *memoryTranslationCache) PutTranslation(key, roomID, eventID string, payload []byte, expires, _ time.Time) {
	if m.entries == nil {
		m.entries = make(map[string]struct {
			roomID, eventID string
			payload         []byte
			expires         time.Time
		})
	}
	m.entries[key] = struct {
		roomID, eventID string
		payload         []byte
		expires         time.Time
	}{roomID: roomID, eventID: eventID, payload: append([]byte(nil), payload...), expires: expires}
}

func (m *memoryTranslationCache) DeleteMessageTranslations(roomID, eventID string) {
	for k, e := range m.entries {
		if e.roomID == roomID && e.eventID == eventID {
			delete(m.entries, k)
		}
	}
}

func (m *memoryTranslationCache) ClearTranslations() { clear(m.entries) }

func TestManagerPersistentCacheSurvivesRestartAndInvalidates(t *testing.T) {
	store := &memoryTranslationCache{}
	calls := 0
	provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
		calls++
		return testResult(request, "bonjour"), nil
	}}

	manager1 := selectedManager(t, provider)
	manager1.SetCacheStore(store)
	manager1.SetCache(true, time.Hour)
	if res, err := manager1.Translate(t.Context(), testMessage, helloRequest()); err != nil || res.Segments[0].Text != "bonjour" {
		t.Fatalf("first translate = %+v, %v", res, err)
	}
	manager1.Close()

	// Fresh manager simulating restart must serve directly from persistent store.
	manager2 := selectedManager(t, provider)
	manager2.SetCacheStore(store)
	manager2.SetCache(true, time.Hour)
	if res, err := manager2.Translate(t.Context(), testMessage, helloRequest()); err != nil || res.Segments[0].Text != "bonjour" {
		t.Fatalf("restarted translate = %+v, %v", res, err)
	}
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}

	// Invalidate clears both L1 and persistent store.
	manager2.Invalidate(testMessage)
	if _, err := manager2.Translate(t.Context(), testMessage, helloRequest()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("provider calls after invalidate = %d, want 2", calls)
	}

	// ClearCache removes persisted entries for subsequent instances too.
	manager2.ClearCache()
	manager2.Close()
	manager3 := selectedManager(t, provider)
	manager3.SetCacheStore(store)
	manager3.SetCache(true, time.Hour)
	if _, err := manager3.Translate(t.Context(), testMessage, helloRequest()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("provider calls after ClearCache = %d, want 3", calls)
	}
}
