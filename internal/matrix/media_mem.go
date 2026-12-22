// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "crychic/internal/matrix/lru"

// memPool is one strictly bounded LRU of media in memory. Callers hold
// MediaManager.mu.
type memPool struct {
	cache *lru.Cache[string, *MediaImage]
}

func newMemPool(maxItems int, maxBytes int64) memPool {
	return memPool{cache: lru.NewBytes[string, *MediaImage](maxItems, maxBytes)}
}

// get returns the entry under key and promotes it.
func (p *memPool) get(key string) *MediaImage {
	mi, _ := p.cache.Get(key)
	return mi
}

func (p *memPool) put(key string, mi *MediaImage, size int64) {
	p.cache.Put(key, mi, size)
}

func (p *memPool) reset() {
	p.cache.Clear()
}

// memGetLocked looks key up in L1.
func (m *MediaManager) memGetLocked(key string) *MediaImage {
	return m.mem.get(key)
}

func (m *MediaManager) storeMem(key string, mi *MediaImage) {
	size := mi.memBytes()
	if size <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failed, key)
	m.mem.put(key, mi, size)
}

// MediaMemoryStats reports current usage and limits of the in-memory L1
// media cache.
type MediaMemoryStats struct {
	Bytes    int64
	MaxBytes int64
	Items    int
	MaxItems int
}

// MemoryStats returns a snapshot of L1 media cache usage and limits.
func (m *MediaManager) MemoryStats() MediaMemoryStats {
	if m == nil || m.mem.cache == nil {
		return MediaMemoryStats{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	items, maxItems, bytes, maxBytes := m.mem.cache.Stats()
	return MediaMemoryStats{
		Bytes:    bytes,
		MaxBytes: maxBytes,
		Items:    items,
		MaxItems: maxItems,
	}
}

// ClearMemoryCache drops every entry from L1 memory without touching L2 disk.
func (m *MediaManager) ClearMemoryCache() {
	if m == nil || m.mem.cache == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mem.reset()
}

// SetMemoryLimits bounds L1 to maxItems entries and maxBytes bytes,
// dropping the least recently used entries over them.
func (m *MediaManager) SetMemoryLimits(maxItems int, maxBytes int64) {
	if m == nil || maxItems <= 0 || maxBytes <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mem.cache.SetLimits(maxItems, maxBytes)
}
