// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import "time"

// SetCache applies the current runtime policy and clears the in-memory cache.
// A zero retention uses the default period.
func (manager *Manager) SetCache(enabled bool, retention time.Duration) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	manager.cacheDisabled = !enabled
	manager.retention = retention
	clear(manager.cache)
}

// SetCacheStore attaches an optional persistent backing store for translations.
func (manager *Manager) SetCacheStore(store CacheStore) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	manager.store = store
}

// ClearCache discards both in-memory and persisted translations.
func (manager *Manager) ClearCache() {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	clear(manager.cache)
	if manager.store != nil {
		manager.store.ClearTranslations()
	}
}

// Invalidate cancels work and removes cached translations for one message.
func (manager *Manager) Invalidate(message MessageRef) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	if task := manager.tasks[message]; task != nil {
		manager.cancelTask(message, task)
	}
	for key := range manager.cache {
		if key.RoomID == message.RoomID && key.EventID == message.EventID {
			delete(manager.cache, key)
		}
	}
	if manager.store != nil {
		manager.store.DeleteMessageTranslations(message.RoomID, message.EventID)
	}
}

// InvalidateRoom stops translations and drops in-memory results when a room is forgotten.
func (manager *Manager) InvalidateRoom(roomID string) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	for message, task := range manager.tasks {
		if message.RoomID == roomID {
			manager.cancelTask(message, task)
		}
	}
	for key := range manager.cache {
		if key.RoomID == roomID {
			delete(manager.cache, key)
		}
	}
}

// Close releases pending work and cached text when its owner exits or reconfigures.
func (manager *Manager) Close() {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	for message, task := range manager.tasks {
		manager.cancelTask(message, task)
	}
	clear(manager.cache)
	manager.provider = nil
}

// SetTimeout applies the deadline for subsequent translation tasks.
func (manager *Manager) SetTimeout(timeout time.Duration) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	manager.timeout = timeout
}
