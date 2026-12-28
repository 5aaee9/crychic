// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// notificationTracker knows which thread notifications are shown and which
// notifications still wait for their images. It is not safe for concurrent
// use.
type notificationTracker struct {
	// threads holds the threads with a shown notification, per account and
	// room.
	threads map[accountRoomKey]map[id.EventID]bool
	pending map[string]*core.Notification
}

func newNotificationTracker() notificationTracker {
	return notificationTracker{
		threads: make(map[accountRoomKey]map[id.EventID]bool),
		pending: make(map[string]*core.Notification),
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

// A newer batch can overtake a pending avatar fetch before Android has any
// history to restore. Carry the unsent messages only while previews stay visible.
func (t *notificationTracker) awaitImages(n *core.Notification) {
	old := t.pending[n.ID]
	if old != nil && old.Conversation != nil && n.Conversation != nil && len(n.Conversation.Messages) > 0 && len(old.Conversation.Messages) > 0 {
		n.Conversation.Messages = slices.Concat(old.Conversation.Messages, n.Conversation.Messages)
		n.Silent = n.Silent && old.Silent
		if !n.Silent && old.Channel.ID != "" && (n.Channel.ID == "" || (!n.Channel.High && old.Channel.High)) {
			n.Channel = old.Channel
		}
	}
	t.pending[n.ID] = n
}

func (t *notificationTracker) finishImages(n *core.Notification) bool {
	if t.pending[n.ID] != n {
		return false
	}
	delete(t.pending, n.ID)
	return true
}

func (t *notificationTracker) dropPending(notificationID string) {
	delete(t.pending, notificationID)
}
