// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

// keyedValues holds a value per key for state that comes and goes, such as
// the actions in flight. The zero V stands for no value and is not kept.
// Reading a held key follows that key alone; reading any other follows which
// keys are held.
type keyedValues[K, V comparable] struct {
	cx    *core.Scope
	items *core.Collection[K, keyedValue[K, V]]
}

type keyedValue[K, V comparable] struct {
	key   K
	value V
}

func newKeyedValues[K, V comparable](cx *core.Scope) *keyedValues[K, V] {
	return &keyedValues[K, V]{cx: cx, items: core.NewCollection(cx, func(v keyedValue[K, V]) K { return v.key }, nil)}
}

func (m *keyedValues[K, V]) Get(key K) V {
	it, _ := m.items.Get(key)
	return it.value
}

// GetUntracked returns key's value without following it.
func (m *keyedValues[K, V]) GetUntracked(key K) V {
	return core.Untracked(m.cx, func() V { return m.Get(key) })
}

// Keys returns the held keys, oldest first. The slice must not be changed.
func (m *keyedValues[K, V]) Keys() []K { return m.items.Keys() }

func (m *keyedValues[K, V]) Set(key K, value V) {
	var none V
	if value == none {
		m.items.Delete(key)
		return
	}
	m.items.Set(keyedValue[K, V]{key: key, value: value})
}

// Update sets key to what fn returns for its value.
func (m *keyedValues[K, V]) Update(key K, fn func(V) V) {
	m.Set(key, fn(m.GetUntracked(key)))
}

// DeleteFunc drops the keys drop reports true for.
func (m *keyedValues[K, V]) DeleteFunc(drop func(K) bool) {
	for _, key := range core.Untracked(m.cx, m.Keys) {
		if drop(key) {
			m.items.Delete(key)
		}
	}
}
