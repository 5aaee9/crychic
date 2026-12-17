// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"

	lksdk "github.com/livekit/server-sdk-go/v2"
)

// keyRing holds a member's frame keys by their 0-255 index.
type keyRing struct {
	mu       sync.RWMutex
	keys     [256][]byte
	current  uint32
	lastUsed atomic.Int32
}

// set derives the AES key for raw media key material under index.
func (r *keyRing) set(index int, raw []byte) error {
	key, err := lksdk.DeriveKeyFromBytes(raw)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys[uint8(index)] = key
	return nil
}

func (r *keyRing) use(index int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current = uint32(uint8(index))
}

func (r *keyRing) GetKey(index uint32) ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if index > 255 || r.keys[index] == nil {
		return nil, fmt.Errorf("no call key at index %d", index)
	}
	r.lastUsed.Store(int32(index) + 1)
	return r.keys[index], nil
}

func (r *keyRing) lastKeyIndex() int {
	return int(r.lastUsed.Load()) - 1
}

func (r *keyRing) CurrentKeyIndex() uint32 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.current
}

func (r *keyRing) hasKey(index int) bool {
	if index < 0 || index > 255 {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.keys[index] != nil
}

func (r *keyRing) hasAny() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, k := range r.keys {
		if k != nil {
			return true
		}
	}
	return false
}

// newMediaKey returns fresh key material of n bytes.
func newMediaKey(n int) []byte {
	key := make([]byte, n)
	_, _ = rand.Read(key)
	return key
}
