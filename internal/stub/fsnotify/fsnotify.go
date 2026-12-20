// SPDX-License-Identifier: AGPL-3.0-or-later

// Package fsnotify is an inert stand-in for github.com/fsnotify/fsnotify.
//
// Only livekit/protocol/utils/configutil imports it for config file watching,
// which crychic never calls. NewWatcher and Add return ErrStubbed so an
// unexpected caller fails loudly. Only the API configutil uses is provided,
// so any new use of the package fails to compile.
package fsnotify

import "errors"

// ErrStubbed is returned by NewWatcher and Add.
var ErrStubbed = errors.New("github.com/fsnotify/fsnotify is stubbed out in crychic")

// Op describes a set of file operations.
type Op uint32

const (
	Create Op = 1 << iota
	Write
	Remove
	Rename
	Chmod
)

// Event represents a file system notification.
type Event struct {
	Name string
	Op   Op
}

// Has reports whether the event includes the given operation.
func (e Event) Has(h Op) bool { return e.Op&h == h }

// Watcher is an inert stand-in for fsnotify.Watcher.
type Watcher struct {
	Events chan Event
	Errors chan error
}

// NewWatcher always fails with ErrStubbed.
func NewWatcher() (*Watcher, error) { return nil, ErrStubbed }

// Add always fails with ErrStubbed.
func (*Watcher) Add(string) error { return ErrStubbed }

// Close returns nil.
func (*Watcher) Close() error { return nil }
