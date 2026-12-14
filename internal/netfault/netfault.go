// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package netfault simulates a poor link or a poor homeserver for the
// developer options. Wrappers read the active configuration on every dial
// and request, so changing it affects the next connection or request
// without rebuilding any client.
package netfault

import (
	"sync"
	"sync/atomic"
)

// Connection is a preset of link impairments.
type Connection uint8

const (
	ConnectionOff Connection = iota
	ConnectionSlow
	ConnectionVerySlow
	ConnectionLossy
)

// Server is a preset of homeserver misbehaviour: the homeserver keeps
// answering, it answers badly.
type Server uint8

const (
	ServerOff Server = iota
	ServerRateLimited
	ServerFailing
	ServerSilent
	ServerGarbled
)

// Config is the simulated pair of link and server faults. The zero value
// simulates nothing.
type Config struct {
	Connection Connection
	Server     Server
}

// Off reports whether nothing is simulated.
func (c Config) Off() bool { return c == Config{} }

// Store holds the live simulation. A nil Store simulates nothing.
type Store struct {
	cur atomic.Pointer[Config]

	mu      sync.Mutex
	changed chan struct{}
}

// NewStore creates a Store that starts with no simulation.
func NewStore() *Store {
	s := &Store{changed: make(chan struct{})}
	s.cur.Store(&Config{})
	return s
}

// Get returns the active simulation.
func (s *Store) Get() Config {
	if s == nil {
		return Config{}
	}
	return *s.cur.Load()
}

// Set chooses the simulation and wakes whatever it was holding, so an
// active fault stops at once instead of at the next timeout.
func (s *Store) Set(c Config) {
	if s == nil || s.Get() == c {
		return
	}
	s.mu.Lock()
	old := s.changed
	s.changed = make(chan struct{})
	s.mu.Unlock()
	s.cur.Store(&c)
	close(old)
}

// Changed returns a channel that the next Set closes.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

var defaultStore = NewStore()

// Get returns the simulation the package-level wrappers apply.
func Get() Config { return defaultStore.Get() }

// Set chooses the simulation the package-level wrappers apply.
func Set(c Config) { defaultStore.Set(c) }
