// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "maunium.net/go/mautrix/id"

// notificationTracker knows which thread notifications are shown and which
// notifications still wait for their images. It is not safe for concurrent
// use.
type notificationTracker struct {
	// threads holds the threads with a shown notification, per account and
	// room.
	threads map[accountRoomKey]map[id.EventID]bool
	// pending tags each notification waiting for its images, by ID, so that a
	// newer one or a dismissal drops it.
	pending map[string]uint64
	seq     uint64
}

func newNotificationTracker() notificationTracker {
	return notificationTracker{
		threads: make(map[accountRoomKey]map[id.EventID]bool),
		pending: make(map[string]uint64),
	}
}

func (t *notificationTracker) addThread(key accountRoomKey, root id.EventID) {
	if t.threads[key] == nil {
		t.threads[key] = make(map[id.EventID]bool)
	}
	t.threads[key][root] = true
}

// removeThread forgets the notification of the thread at root and reports
// whether there was one.
func (t *notificationTracker) removeThread(key accountRoomKey, root id.EventID) bool {
	if !t.threads[key][root] {
		return false
	}
	delete(t.threads[key], root)
	return true
}

// takeThreads forgets the thread notifications of a room and returns their
// roots.
func (t *notificationTracker) takeThreads(key accountRoomKey) map[id.EventID]bool {
	roots := t.threads[key]
	delete(t.threads, key)
	return roots
}

// awaitImages marks notificationID as waiting for its images, in place of
// any earlier wait, and returns the tag to pass to finishImages.
func (t *notificationTracker) awaitImages(notificationID string) uint64 {
	t.seq++
	t.pending[notificationID] = t.seq
	return t.seq
}

// finishImages ends the wait tagged seq and reports whether the notification
// may still show.
func (t *notificationTracker) finishImages(notificationID string, seq uint64) bool {
	if t.pending[notificationID] != seq {
		return false
	}
	delete(t.pending, notificationID)
	return true
}

func (t *notificationTracker) dropPending(notificationID string) {
	delete(t.pending, notificationID)
}
