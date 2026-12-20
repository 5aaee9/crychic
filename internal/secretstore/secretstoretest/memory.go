// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package secretstoretest provides an isolated store for tests.
package secretstoretest

import (
	"sync"

	"crychic/internal/secretstore"
)

// Memory stores secrets in memory. The zero value is ready for use.
type Memory struct {
	mutex   sync.RWMutex
	values  map[string]string
	Backend secretstore.BackendInfo
}

var (
	_ secretstore.Store     = (*Memory)(nil)
	_ secretstore.Describer = (*Memory)(nil)
)

func (store *Memory) Get(account string) (string, bool, error) {
	store.mutex.RLock()
	defer store.mutex.RUnlock()
	value, found := store.values[account]
	return value, found, nil
}

func (store *Memory) Set(account, value string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.values == nil {
		store.values = make(map[string]string)
	}
	store.values[account] = value
	return nil
}

func (store *Memory) Delete(account string) error {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	delete(store.values, account)
	return nil
}

func (store *Memory) DescribeBackend() secretstore.BackendInfo {
	if store == nil {
		return secretstore.BackendInfo{}
	}
	store.mutex.RLock()
	b := store.Backend
	store.mutex.RUnlock()
	if b.Kind != "" || b.Name != "" || b.Detail != "" || b.Service != "" {
		return b
	}
	return secretstore.BackendInfo{
		Kind:      "memory",
		Name:      "Memory",
		Available: true,
	}
}
