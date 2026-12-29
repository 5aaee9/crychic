// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

type keyboardFloorHost struct {
	mu      sync.Mutex
	nextID  uint64
	floors  map[uint64]core.Points
	applied core.Points
}

var (
	keyboardFloorHostsMu sync.Mutex
	keyboardFloorHosts   = map[*core.Env]*keyboardFloorHost{}
)

func keyboardFloorHostFor(env *core.Env) *keyboardFloorHost {
	keyboardFloorHostsMu.Lock()
	defer keyboardFloorHostsMu.Unlock()
	h := keyboardFloorHosts[env]
	if h == nil {
		h = &keyboardFloorHost{floors: make(map[uint64]core.Points)}
		keyboardFloorHosts[env] = h
	}
	return h
}

func (h *keyboardFloorHost) syncLocked(cx *core.Scope, env *core.Env) {
	var best core.Points
	for _, v := range h.floors {
		if v > best {
			best = v
		}
	}
	if len(h.floors) == 0 {
		keyboardFloorHostsMu.Lock()
		if keyboardFloorHosts[env] == h {
			delete(keyboardFloorHosts, env)
		}
		keyboardFloorHostsMu.Unlock()
	}
	if best == h.applied {
		return
	}
	h.applied = best
	cx.SetKeyboardFloor(best)
}

// keyboardFloorReservation holds a scope-bound minimum keyboard height on a
// surface so overlapping callers (such as keyboard-replacing panels) share the
// highest active floor and always release their own reservation on cleanup.
type keyboardFloorReservation struct {
	cx     *core.Scope
	env    *core.Env
	host   *keyboardFloorHost
	id     uint64
	closed bool
}

func reserveKeyboardFloor(cx *core.Scope, height core.Points) *keyboardFloorReservation {
	if height < 0 {
		height = 0
	}
	env := cx.Env()
	host := keyboardFloorHostFor(env)
	host.mu.Lock()
	host.nextID++
	id := host.nextID
	host.floors[id] = height
	host.syncLocked(cx, env)
	host.mu.Unlock()

	r := &keyboardFloorReservation{cx: cx, env: env, host: host, id: id}
	cx.Cleanup(r.Release)
	return r
}

func (r *keyboardFloorReservation) Set(height core.Points) {
	if r == nil {
		return
	}
	if height < 0 {
		height = 0
	}
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	if r.closed {
		return
	}
	if r.host.floors[r.id] == height {
		return
	}
	r.host.floors[r.id] = height
	r.host.syncLocked(r.cx, r.env)
}

func (r *keyboardFloorReservation) Release() {
	if r == nil {
		return
	}
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	delete(r.host.floors, r.id)
	r.host.syncLocked(r.cx, r.env)
}
