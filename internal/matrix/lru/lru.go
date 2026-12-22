// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package lru provides the bounded in-memory cache behind the event, media
// and preview caches.
package lru

import (
	"container/list"
	"iter"
	"time"
)

// node is one element of a Cache. size is the entry's cost against
// maxBytes (0 when the cache is item-count bounded only); expires, when
// non-zero, is the deadline after which the entry reads as absent.
type node[K comparable, V any] struct {
	key     K
	value   V
	size    int64
	expires time.Time
}

// Cache is a bounded LRU keyed by K, backed by a doubly linked list.
// Callers hold the owning mutex; the cache itself is not synchronized.
//
// Bounds are soft in two deliberate ways inherited from the caches it
// replaced: the item bound is enforced after insertion (so a cache with
// capacity 1 still holds its sole entry), and maxBytes keeps the newest
// entry even when it alone exceeds the budget.
type Cache[K comparable, V any] struct {
	order    *list.List
	items    map[K]*list.Element
	bytes    int64
	maxItems int           // <= 0 means unbounded
	maxBytes int64         // <= 0 means unbounded
	ttl      time.Duration // <= 0 means entries never expire
}

func New[K comparable, V any](maxItems int) *Cache[K, V] {
	return &Cache[K, V]{
		order:    list.New(),
		items:    make(map[K]*list.Element),
		maxItems: maxItems,
	}
}

func NewBytes[K comparable, V any](maxItems int, maxBytes int64) *Cache[K, V] {
	c := New[K, V](maxItems)
	c.maxBytes = maxBytes
	return c
}

func NewTTL[K comparable, V any](maxItems int, ttl time.Duration) *Cache[K, V] {
	c := New[K, V](maxItems)
	c.ttl = ttl
	return c
}

func (c *Cache[K, V]) entryOf(el *list.Element) *node[K, V] {
	e, _ := el.Value.(*node[K, V])
	return e
}

func (c *Cache[K, V]) expired(e *node[K, V], now time.Time) bool {
	return c.ttl > 0 && !e.expires.IsZero() && !now.Before(e.expires)
}

// Get returns the value for key, promoting it. An expired entry is
// dropped and reports a miss.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	var zero V
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	if c.expired(c.entryOf(el), time.Now()) {
		c.removeElement(el)
		return zero, false
	}
	c.order.MoveToFront(el)
	return c.entryOf(el).value, true
}

// Peek returns the value for key without promoting it or dropping an
// expired entry; the TTL cache uses it only through Get.
func (c *Cache[K, V]) Peek(key K) (V, bool) {
	var zero V
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	return c.entryOf(el).value, true
}

// Put inserts or replaces key's value and promotes it, then evicts from
// the tail until both bounds hold (keeping at least one entry).
func (c *Cache[K, V]) Put(key K, value V, size int64) {
	var el *list.Element
	if existing, ok := c.items[key]; ok {
		entry := c.entryOf(existing)
		c.bytes += size - entry.size
		entry.value = value
		entry.size = size
		entry.expires = c.deadline()
		c.order.MoveToFront(existing)
		el = existing
	} else {
		entry := &node[K, V]{key: key, value: value, size: size, expires: c.deadline()}
		el = c.order.PushFront(entry)
		c.items[key] = el
		c.bytes += size
	}
	c.evictTail(el)
}

func (c *Cache[K, V]) deadline() time.Time {
	if c.ttl <= 0 {
		return time.Time{}
	}
	return time.Now().Add(c.ttl)
}

// evictTail drops least-recently-used entries (other than keep) while the
// cache is over either bound.
func (c *Cache[K, V]) evictTail(keep *list.Element) {
	for c.order.Len() > 1 && c.overLimit() {
		tail := c.order.Back()
		if tail == nil || tail == keep {
			break
		}
		c.removeElement(tail)
	}
}

func (c *Cache[K, V]) overLimit() bool {
	if c.maxItems > 0 && c.order.Len() > c.maxItems {
		return true
	}
	return c.maxBytes > 0 && c.bytes > c.maxBytes
}

func (c *Cache[K, V]) removeElement(el *list.Element) {
	entry := c.entryOf(el)
	c.bytes -= entry.size
	c.order.Remove(el)
	delete(c.items, entry.key)
}

// Remove drops key if present.
func (c *Cache[K, V]) Remove(key K) {
	if el, ok := c.items[key]; ok {
		c.removeElement(el)
	}
}

// Clear drops every entry.
func (c *Cache[K, V]) Clear() {
	c.order.Init()
	clear(c.items)
	c.bytes = 0
}

// Touch promotes key, inserting it with the zero value when absent, then
// evicts least-recently-used keys while over the item bound, never
// evicting keep or pinned. It returns the evicted keys.
func (c *Cache[K, V]) Touch(key, pinned K) []K {
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
	} else {
		var zero V
		entry := &node[K, V]{key: key, value: zero}
		c.items[key] = c.order.PushFront(entry)
	}
	if c.maxItems <= 0 {
		return nil
	}
	var evicted []K
	for c.order.Len() > c.maxItems {
		var victim *list.Element
		for el := c.order.Back(); el != nil; el = el.Prev() {
			k := c.entryOf(el).key
			if k != pinned && k != key {
				victim = el
				break
			}
		}
		if victim == nil {
			break
		}
		evicted = append(evicted, c.entryOf(victim).key)
		c.removeElement(victim)
	}
	return evicted
}

// SetLimits changes the cache's bounds, dropping least-recently-used
// entries until it is within them.
func (c *Cache[K, V]) SetLimits(maxItems int, maxBytes int64) {
	c.maxItems, c.maxBytes = maxItems, maxBytes
	c.evictTail(nil)
}

// All iterates over the entries in no particular order, without promoting
// them. The loop may remove the entry it is on.
func (c *Cache[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for key, el := range c.items {
			if !yield(key, c.entryOf(el).value) {
				return
			}
		}
	}
}

// Stats returns the current item and byte usage along with configured limits.
func (c *Cache[K, V]) Stats() (items, maxItems int, bytes, maxBytes int64) {
	return c.order.Len(), c.maxItems, c.bytes, c.maxBytes
}
