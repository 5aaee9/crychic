// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// Subscribe even before the store is available. Callbacks borrow store data
// only for the duration of the read lock.
func withStore(a *App, observe func(), fn func(*state.Store)) {
	observe()
	if a.store != nil {
		a.store.WithRLock(fn)
	}
}

func withRoomListStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeRoomList, fn)
}

func readRoomList[T any](a *App, fn func(*state.Store) T) (value T) {
	withRoomListStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withActiveTimelineStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeActiveTimeline, fn)
}

func readActiveTimeline[T any](a *App, fn func(*state.Store) T) (value T) {
	withActiveTimelineStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withAccountStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeAccountState, fn)
}

func readAccount[T any](a *App, fn func(*state.Store) T) (value T) {
	withAccountStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withMembersStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeMembers, fn)
}

func readMembers[T any](a *App, fn func(*state.Store) T) (value T) {
	withMembersStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withPresenceStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observePresence, fn)
}

func readPresence[T any](a *App, fn func(*state.Store) T) (value T) {
	withPresenceStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withCallsStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeCalls, fn)
}

func readCalls[T any](a *App, fn func(*state.Store) T) (value T) {
	withCallsStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withThreadsStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeThreads, fn)
}

func readThreads[T any](a *App, fn func(*state.Store) T) (value T) {
	withThreadsStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withInvitesStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeInvites, fn)
}

func readInvites[T any](a *App, fn func(*state.Store) T) (value T) {
	withInvitesStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func withScheduledStore(a *App, fn func(*state.Store)) {
	withStore(a, a.observeScheduled, fn)
}

func readScheduled[T any](a *App, fn func(*state.Store) T) (value T) {
	withScheduledStore(a, func(st *state.Store) { value = fn(st) })
	return value
}

func readRoom[T any](a *App, roomID id.RoomID, fn func(r *state.Room) T) (value T) {
	withRoomListStore(a, func(st *state.Store) {
		if room := st.Rooms[roomID]; room != nil {
			value = fn(room)
		}
	})
	return value
}

func readTimelineRoom[T any](a *App, roomID id.RoomID, fn func(r *state.Room) T) (value T) {
	withRoomListStore(a, func(st *state.Store) {
		if room := st.TimelineRoomLocked(roomID); room != nil {
			value = fn(room)
		}
	})
	return value
}
